package billingexpr

import (
	"fmt"
	"math"

	"github.com/shopspring/decimal"
)

// quotaConversion converts raw expression output to quota based on the
// expression version. This is the central dispatch point for future versions
// that may use a different conversion formula.
func quotaConversion(exprOutput float64, snap *BillingSnapshot) float64 {
	switch snap.ExprVersion {
	default: // v1: coefficients are $/1M tokens prices
		return exprOutput / 1_000_000 * snap.QuotaPerUnit
	}
}

// ComputeTieredQuota runs the Expr from a frozen BillingSnapshot against
// actual token counts and returns the settlement result.
func ComputeTieredQuota(snap *BillingSnapshot, params TokenParams) (TieredResult, error) {
	return ComputeTieredQuotaWithRequest(snap, params, RequestInput{})
}

func ComputeTieredQuotaWithRequest(snap *BillingSnapshot, params TokenParams, request RequestInput) (TieredResult, error) {
	return ComputePricedTieredQuota(snap, params, request, nil)
}

func ComputePricedTieredQuota(snap *BillingSnapshot, params TokenParams, request RequestInput, usage []PricedUsage) (TieredResult, error) {
	entry, err := compileFromCacheByHash(snap.ExprString, snap.ExprHash)
	if err != nil {
		return TieredResult{}, err
	}
	cost, trace, err := runProgram(entry.prog, params, request)
	if err != nil {
		return TieredResult{}, err
	}
	result := TieredResult{MatchedTier: trace.MatchedTier, CrossedTier: trace.MatchedTier != snap.EstimatedTier}
	if len(usage) > 0 {
		cost = result.priceTokens(entry, usage, cost, trace)
	}
	if !isFinite(cost) {
		return TieredResult{}, fmt.Errorf("billing expression returned a non-finite cost")
	}
	result.ActualQuotaBeforeGroup = quotaConversion(cost, snap)
	result.ActualQuotaAfterGroup = QuotaRound(result.ActualQuotaBeforeGroup * snap.GroupRatio)
	return result, nil
}

func (result *TieredResult) priceTokens(entry *cachedEntry, usage []PricedUsage, cost float64, trace TraceResult) float64 {
	explicit := entry.usedVars["param:service_tier"]
	prices := entry.pricing.branches[trace.MatchedTier]
	parts := make([]BillingPart, len(usage))
	base := prices.Request
	changed := false
	for i, group := range usage {
		part := &parts[i]
		part.ServiceTier = group.ServiceTier
		if explicit {
			part.Status = "explicit"
			group.Rates = TokenRates{1, 1, 1, 1}
		}
		part.Terms = group.terms(prices)
		for _, term := range part.Terms {
			base += term.Tokens * term.Price
			if term.Ratio != 1 && term.Price != 0 {
				changed = true
			}
		}
	}

	// NOTE: The expression, not the price decomposition, owns request/time rules and custom math.
	branchCost := cost
	if trace.MatchedTier != "" {
		branchCost = trace.Cost
	} else if entry.pricing.wrapped {
		branchCost = base
	}
	factor := 1.0
	if entry.pricing.wrapped && branchCost != 0 {
		factor = cost / branchCost
	}
	if prices.Tokens == nil || !isFinite(factor) || math.Abs(branchCost-base) > 1e-10*math.Abs(branchCost) {
		status := "unsupported"
		if explicit {
			status = "explicit"
		}
		usd := cost / 1_000_000
		part := BillingPart{Status: status, EvaluatedUSD: &usd, Multiplier: 1}
		if len(usage) == 1 {
			part.ServiceTier = usage[0].ServiceTier
		}
		result.Parts = []BillingPart{part}
		return cost
	}
	for i := range parts {
		parts[i].Multiplier = factor
	}
	parts[0].FixedUSD = prices.Request / 1_000_000
	result.Parts = parts
	if !changed {
		return cost
	}
	if len(usage) == 1 {
		result.AppliedRates = &usage[0].Rates
	}
	adjusted := decimal.NewFromFloat(prices.Request)
	for _, part := range parts {
		for _, term := range part.Terms {
			amount := decimal.NewFromFloat(term.Tokens).Mul(decimal.NewFromFloat(term.Price))
			adjusted = adjusted.Add(amount.Mul(decimal.NewFromFloat(term.Ratio)))
		}
	}
	return adjusted.Mul(decimal.NewFromFloat(factor)).InexactFloat64()
}

func (u PricedUsage) terms(prices UnitPrices) []BillingTerm {
	terms := make([]BillingTerm, 0, len(prices.Tokens))
	add := func(key string, tokens, ratio float64) {
		if price, ok := prices.Tokens[key]; ok && tokens != 0 {
			terms = append(terms, BillingTerm{Key: key, Tokens: tokens, Price: price, Ratio: ratio})
		}
	}
	add("p", u.Tokens.P, u.Rates.Input)
	add("c", u.Tokens.C, u.Rates.Output)
	add("cr", u.Tokens.CR, u.Rates.CacheRead)
	add("cc", u.Tokens.CC, u.Rates.CacheWrite)
	add("cc1h", u.Tokens.CC1h, u.Rates.CacheWrite)
	add("img", u.Tokens.Img, u.Rates.Input)
	add("img_o", u.Tokens.ImgO, u.Rates.Output)
	add("ai", u.Tokens.AI, u.Rates.Input)
	add("ao", u.Tokens.AO, u.Rates.Output)
	return terms
}
