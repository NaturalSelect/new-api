package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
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
	input, output, read, write, longWrite tierAmount
	conflicting                           bool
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
		if strings.HasSuffix(id, ":batch") {
			warnings = append(warnings, model+": batch models do not define service tiers")
			continue
		}
		if !publicTierModel.MatchString(id) {
			warnings = append(warnings, fmt.Sprintf("%q: expected an explicit model name or author/slug", model))
			continue
		}
		selected[model] = id
	}
	if len(models) == 0 {
		return nil, nil, fmt.Errorf("at least one explicit model is required")
	}
	if len(selected) == 0 {
		return map[string]publicTierRates{}, warnings, nil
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
	warnings = append(warnings, notes...)
	slices.Sort(warnings)
	if err := ctx.Err(); err != nil && (context.Cause(ctx) != errTierFetchTimeout || len(rates) == 0) {
		return nil, nil, err
	}
	return rates, warnings, err
}

func readTierData(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("pricing response exceeds %d bytes", limit)
	}
	return data, err
}

// NOTE: Canonical decimal strings keep prices comparable without rounding to binary floats before division.
type tierAmount string

const invalidTierAmount tierAmount = "invalid"

func tierPrice(s string) tierAmount {
	if s == "" || s == "-" {
		return ""
	}
	if len(s) > 80 {
		return invalidTierAmount
	}
	v, err := decimal.NewFromString(s)
	if err != nil || !v.IsPositive() || v.Exponent() < -324 || v.Exponent() > 308 {
		return invalidTierAmount
	}
	return tierAmount(v.String())
}

func (table publicTierTable) add(tier string, price publicTierPrices) {
	if tier == "priority" {
		tier = "fast"
	}
	if previous, ok := table[tier]; ok && previous != price {
		price = publicTierPrices{conflicting: true}
	}
	table[tier] = price
}

// NOTE: Divide decimal list prices before rounding; 1.20 / 0.40 must match 24 / 8 exactly.
func tierPriceRatio(price, standard tierAmount) float64 {
	if price == "" || standard == "" || price == invalidTierAmount || standard == invalidTierAmount {
		return 0
	}
	ratio := decimal.RequireFromString(string(price)).Rat()
	value, _ := ratio.Quo(ratio, decimal.RequireFromString(string(standard)).Rat()).Float64()
	return value
}

func (p publicTierPrices) relativeTo(base publicTierPrices) (ratio_setting.ServiceTierRate, string) {
	const invalid = "invalid or non-positive prices"
	if p.conflicting || base.conflicting {
		return ratio_setting.ServiceTierRate{}, "conflicting prices within the same context or deployment"
	}
	for _, pair := range []struct{ price, standard tierAmount }{
		{p.read, base.read}, {p.write, base.write}, {p.longWrite, base.longWrite},
	} {
		if pair.price == invalidTierAmount || pair.standard == invalidTierAmount {
			return ratio_setting.ServiceTierRate{}, invalid
		}
		if pair.price != "" && pair.standard == "" {
			return ratio_setting.ServiceTierRate{}, "missing standard cache prices"
		}
	}
	input := tierPriceRatio(p.input, base.input)
	cache := func(price, standard tierAmount) float64 {
		if price == "" {
			return input
		}
		return tierPriceRatio(price, standard)
	}
	write := cache(p.write, base.write)
	if p.longWrite != "" {
		longWrite := tierPriceRatio(p.longWrite, base.longWrite)
		if p.write != "" && longWrite != write {
			return ratio_setting.ServiceTierRate{}, "conflicting prices for different cache write durations"
		}
		write = longWrite
	}
	output := tierPriceRatio(p.output, base.output)
	read := cache(p.read, base.read)
	for _, v := range []float64{input, output, read, write} {
		if !(v > 0) || math.IsInf(v, 0) {
			return ratio_setting.ServiceTierRate{}, invalid
		}
	}
	return ratio_setting.ServiceTierRate{Input: input, Output: output, CacheRead: read, CacheWrite: write}, ""
}

// NOTE: Compare ratios, never absolute prices, across deployments or context lengths.
func resolvePublicTierRates(model string, tables []publicTierTable) (publicTierRates, []string) {
	rates := make(publicTierRates)
	var warnings []string
	rejected := make(map[string]string)
	for _, table := range tables {
		base, hasBase := table["standard"]
		for tier, price := range table {
			if tier == "standard" || rejected[tier] != "" {
				continue
			}
			if !hasBase {
				rejected[tier] = "missing standard prices for the same context or deployment"
				continue
			}
			rate, reason := price.relativeTo(base)
			if reason != "" {
				rejected[tier] = reason
			} else if previous, ok := rates[tier]; ok && previous != rate {
				rejected[tier] = "conflicting prices: multipliers differ across context lengths or deployments"
			} else {
				rates[tier] = rate
			}
		}
	}
	if len(rates) == 0 && len(rejected) == 0 {
		warnings = append(warnings, model+": no published service tier prices")
	}
	for tier, reason := range rejected {
		delete(rates, tier)
		warnings = append(warnings, fmt.Sprintf("%s: skipped %s (%s)", model, tier, reason))
	}
	if fast, ok := rates["fast"]; ok {
		rates["priority"] = fast
	}
	return rates, warnings
}
