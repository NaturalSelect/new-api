package controller

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type openRouterOverride struct {
	openRouterRates
	MinPromptTokens *int     `json:"min_prompt_tokens"`
	UTCStart        *int     `json:"utc_start"`
	UTCEnd          *int     `json:"utc_end"`
	UTCDays         []string `json:"utc_days"`
}

type openRouterPrices map[string]string

var openRouterTokenVars = []string{"p", "c", "cr", "cc", "cc1h", "img", "img_o", "ai", "ao"}

func (r openRouterRates) tokenPrices() openRouterPrices {
	prices := openRouterPrices{}
	for variable, raw := range map[string]string{
		"p": r.Prompt, "c": r.Completion, "cr": r.InputCacheRead,
		"cc": r.InputCacheWrite, "cc1h": r.CacheWrite1h,
		"img": r.Image, "img_o": r.ImageOutput, "ai": r.Audio, "ao": r.AudioOutput,
	} {
		if price, ok := parseOpenRouterFloat(raw); ok {
			prices[variable] = decimal.NewFromFloat(price).Shift(6).String()
		}
	}
	return prices
}

func (prices openRouterPrices) rate(variable string) string {
	if price := prices[variable]; price != "" {
		return price
	}
	// NOTE: A variable used in any tier is excluded from p or c in every tier.
	if variable == "img_o" || variable == "ao" {
		return prices["c"]
	}
	return prices["p"]
}

func (prices openRouterPrices) tier(label string, used openRouterPrices) string {
	var terms []string
	for _, variable := range openRouterTokenVars {
		if used[variable] == "" {
			continue
		}
		terms = append(terms, variable+" * "+prices.rate(variable))
	}
	return fmt.Sprintf(`tier(%q, %s)`, label, strings.Join(terms, " + "))
}

func (pricing openRouterPricing) billingExpr() string {
	// NOTE: Bound expression expansion for untrusted upstream responses.
	if len(pricing.Overrides) == 0 || len(pricing.Overrides) > 64 {
		return ""
	}
	base := pricing.tokenPrices()
	if base["p"] == "" || base["c"] == "" {
		return ""
	}
	used := maps.Clone(base)
	prices := make([]openRouterPrices, len(pricing.Overrides))
	lengthOnly := true
	for i, rule := range pricing.Overrides {
		prices[i] = rule.tokenPrices()
		maps.Copy(used, prices[i])
		if rule.MinPromptTokens == nil || rule.UTCStart != nil || rule.UTCEnd != nil || rule.UTCDays != nil {
			lengthOnly = false
		}
	}
	if lengthOnly {
		return pricing.contextExpr(base, prices, used)
	}

	var branches []string
	standard := base.tier("base", used)
	for i, rule := range pricing.Overrides {
		condition, label := rule.condition()
		if condition == "" || len(prices[i]) == 0 {
			continue
		}
		current := maps.Clone(base)
		maps.Copy(current, prices[i])
		branches = append(branches, condition+" ? "+current.tier(label, used))
		// NOTE: Later matching overrides win per price key, not per row.
		next := maps.Clone(base)
		for variable, price := range prices[i] {
			if previous := base.rate(variable); price != previous {
				next[variable] = "(" + condition + " ? " + price + " : " + previous + ")"
			}
		}
		base = next
	}
	if len(branches) == 0 {
		return ""
	}
	slices.Reverse(branches)
	return strings.Join(append(branches, standard), " : ")
}

func (pricing openRouterPricing) contextExpr(base openRouterPrices, prices []openRouterPrices, used openRouterPrices) string {
	var limits []int
	for i, rule := range pricing.Overrides {
		if *rule.MinPromptTokens >= 0 && len(prices[i]) > 0 {
			limits = append(limits, *rule.MinPromptTokens)
		}
	}
	if len(limits) == 0 {
		return ""
	}
	// NOTE: Sort the intervals for the visual editor, but apply price keys in upstream order.
	slices.Sort(limits)
	var parts []string
	label, current := "standard", base
	for _, limit := range slices.Compact(limits) {
		parts = append(parts, fmt.Sprintf("len <= %d ? %s", limit, current.tier(label, used)))
		current = maps.Clone(base)
		for i, rule := range pricing.Overrides {
			if threshold := *rule.MinPromptTokens; threshold >= 0 && threshold <= limit {
				maps.Copy(current, prices[i])
			}
		}
		label = fmt.Sprintf("over_%d", limit)
	}
	return strings.Join(append(parts, current.tier("long_context", used)), " : ")
}

func (rule openRouterOverride) condition() (string, string) {
	var conditions, labels []string
	if rule.MinPromptTokens != nil {
		if *rule.MinPromptTokens < 0 {
			return "", ""
		}
		threshold := fmt.Sprintf("len > %d", *rule.MinPromptTokens)
		conditions = append(conditions, threshold)
		labels = append(labels, threshold)
	}
	if rule.UTCDays != nil {
		if len(rule.UTCDays) == 0 || len(rule.UTCDays) > 7 {
			return "", ""
		}
		var days, names []string
		for _, day := range rule.UTCDays {
			for d := time.Sunday; d <= time.Saturday; d++ {
				if strings.EqualFold(day, d.String()) {
					days = append(days, strconv.Itoa(int(d)))
					names = append(names, d.String()[:3])
					break
				}
			}
		}
		if len(days) != len(rule.UTCDays) {
			return "", ""
		}
		conditions = append(conditions, `weekday("UTC") in [`+strings.Join(days, ", ")+"]")
		labels = append(labels, strings.Join(names, ","))
	}
	if rule.UTCStart != nil || rule.UTCEnd != nil {
		if rule.UTCStart == nil || rule.UTCEnd == nil {
			return "", ""
		}
		start, end := *rule.UTCStart, *rule.UTCEnd
		if start < 0 || start >= 2400 || start%100 >= 60 || end < 0 || end > 2400 || end%100 >= 60 || start == end {
			return "", ""
		}
		join := "&&"
		if start > end {
			join = "||"
		}
		const clock = `hour("UTC") * 100 + minute("UTC")`
		conditions = append(conditions, fmt.Sprintf("(%s >= %d %s %s < %d)", clock, start, join, clock, end))
		labels = append(labels, fmt.Sprintf("%02d:%02d-%02d:%02d", start/100, start%100, end/100, end%100))
	}
	return strings.Join(conditions, " && "), strings.Join(labels, " ") + " UTC"
}
