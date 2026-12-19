package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
)

const (
	openRouterTierModelsURL = "https://openrouter.ai/api/v1/models"
	openAITierPricingURL    = "https://developers.openai.com/api/docs/pricing.md"
)

var publicTierClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var publicTierModel = regexp.MustCompile(`^([a-z0-9][a-z0-9_.-]*/)?[a-z0-9][a-z0-9_.:-]*$`)

type publicTierRates = map[string]ratio_setting.ServiceTierRate

type publicTierPrices struct {
	input, output, read, write, longWrite float64
}

type publicTierTable map[string]publicTierPrices

func FetchPublicServiceTierRates(ctx context.Context, source string, models []string) (map[string]map[string]ratio_setting.ServiceTierRate, []string, error) {
	return fetchPublicTierRates(ctx, publicTierClient, source, models)
}

func fetchPublicTierRates(ctx context.Context, client *http.Client, source string, models []string) (map[string]publicTierRates, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	var warnings []string
	selected := make(map[string]string)
	for _, model := range models {
		id := strings.ToLower(strings.TrimSpace(model))
		if !publicTierModel.MatchString(id) {
			warnings = append(warnings, fmt.Sprintf("%q: expected an explicit model name or author/slug", model))
			continue
		}
		selected[model] = id
	}
	if len(selected) == 0 {
		return nil, warnings, fmt.Errorf("at least one explicit model is required")
	}
	var rates map[string]publicTierRates
	var notes []string
	var err error
	switch source {
	case "openrouter":
		rates, notes, err = fetchOpenRouterTierRates(ctx, client, selected)
	case "openai":
		rates, notes, err = fetchOpenAITierRates(ctx, client, selected)
	default:
		return nil, nil, fmt.Errorf("unsupported service tier source %q", source)
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	warnings = append(warnings, notes...)
	slices.Sort(warnings)
	return rates, warnings, err
}

func readTierData(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("pricing response exceeds %d bytes", limit)
	}
	return data, err
}

func tierPrice(s string) float64 {
	if s == "" || s == "-" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return -1
	}
	return v
}

func (table publicTierTable) add(tier string, price publicTierPrices) {
	if tier == "priority" {
		tier = "fast"
	}
	if previous, ok := table[tier]; ok && previous != price {
		price = publicTierPrices{}
	}
	table[tier] = price
}

// NOTE: Divide decimal list prices before rounding; 1.20 / 0.40 must match 24 / 8 exactly.
func tierPriceRatio(price, standard float64) float64 {
	if price <= 0 || standard <= 0 {
		return 0
	}
	ratio := decimal.NewFromFloat(price).Rat()
	value, _ := ratio.Quo(ratio, decimal.NewFromFloat(standard).Rat()).Float64()
	return value
}

func (p publicTierPrices) relativeTo(base publicTierPrices) ratio_setting.ServiceTierRate {
	input := tierPriceRatio(p.input, base.input)
	cache := func(price, standard float64) float64 {
		if price < 0 || standard < 0 {
			return 0
		}
		if price == 0 || standard == 0 {
			return input
		}
		return tierPriceRatio(price, standard)
	}
	if p.longWrite < 0 || base.longWrite < 0 {
		return ratio_setting.ServiceTierRate{}
	}
	write := cache(p.write, base.write)
	if p.longWrite != 0 && base.longWrite != 0 {
		longWrite := cache(p.longWrite, base.longWrite)
		if p.write != 0 && base.write != 0 && longWrite != write {
			return ratio_setting.ServiceTierRate{}
		}
		write = longWrite
	}
	output := tierPriceRatio(p.output, base.output)
	read := cache(p.read, base.read)
	for _, v := range []float64{input, output, read, write} {
		if !(v > 0) || math.IsInf(v, 0) {
			return ratio_setting.ServiceTierRate{}
		}
	}
	return ratio_setting.ServiceTierRate{Input: input, Output: output, CacheRead: read, CacheWrite: write}
}

// NOTE: Compare ratios, never absolute prices, across independent provider/deployment tables.
func resolvePublicTierRates(model string, tables []publicTierTable) (publicTierRates, []string) {
	rates := make(publicTierRates)
	var warnings []string
	for _, table := range tables {
		for tier, price := range table {
			if tier == "standard" {
				continue
			}
			rate := price.relativeTo(table["standard"])
			if previous, ok := rates[tier]; ok && previous != rate {
				rate = ratio_setting.ServiceTierRate{}
			}
			rates[tier] = rate
		}
	}
	if len(rates) == 0 {
		warnings = append(warnings, model+": no published service tier prices")
	}
	for tier, rate := range rates {
		if rate.Input == 0 {
			delete(rates, tier)
			warnings = append(warnings, fmt.Sprintf("%s: skipped %s (missing, invalid or conflicting prices for the same provider and model version)", model, tier))
		}
	}
	if fast, ok := rates["fast"]; ok {
		rates["priority"] = fast
	}
	return rates, warnings
}
