package service

import (
	"fmt"
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
)

// NOTE: Round accumulated usage once per tier, not once per turn.
type RealtimeBilling struct {
	dto.RealtimeUsage
	requestedTier string
	tiers         map[string]*realtimeTier
	quota         int
}

type realtimeTier struct {
	dto.RealtimeUsage
	quota       int
	calculation billingCalculation
}

func (b *RealtimeBilling) Consume(info *relaycommon.RelayInfo, usage *dto.RealtimeUsage, requestedTier string) error {
	u := *usage
	u.InputTokens, u.OutputTokens = u.BillableTokenCounts()
	u.TotalTokens = max(u.TotalTokens, u.InputTokens+u.OutputTokens)
	normalizeAudioDetails(u.InputTokens, u.OutputTokens, &u.InputTokenDetails, &u.OutputTokenDetails)
	if u.TotalTokens == 0 {
		return nil
	}
	if b.TotalTokens == 0 {
		b.requestedTier = requestedTier
	} else if b.requestedTier != requestedTier {
		b.requestedTier = ""
	}
	b.Add(&u)
	if b.tiers == nil {
		b.tiers = make(map[string]*realtimeTier)
		if info.ServiceTierRates == nil {
			info.ServiceTierRates = ratio_setting.CurrentServiceTierRates()
		}
	}
	tier := b.tiers[info.UpstreamServiceTier]
	if tier == nil {
		tier = &realtimeTier{}
		b.tiers[info.UpstreamServiceTier] = tier
	}
	tier.Add(&u)
	if info.PriceData.UsePrice || info.TieredBillingSnapshot != nil {
		return nil
	}

	quota, calculation := calculateAudioQuota(info.PriceData, info.TokenPricing(), tier.InputTokenDetails, tier.OutputTokenDetails)
	tier.calculation = calculation
	b.quota += quota - tier.quota
	tier.quota = quota

	// NOTE: Reserve includes the initial hold. Direct wallet charges would be settled twice.
	if info.Billing == nil || b.quota <= info.Billing.GetPreConsumedQuota() {
		return nil
	}
	if info.BillingSource == BillingSourceWallet && b.quota > info.UserQuota {
		return fmt.Errorf("insufficient balance for realtime session: need %d, available %d", b.quota, info.UserQuota)
	}
	return info.Billing.Reserve(b.quota)
}

func (b *RealtimeBilling) finalQuota(info *relaycommon.RelayInfo) (int, *billingexpr.TieredResult) {
	// NOTE: An idle session.update after the last response must not affect pricing.
	info.UpstreamServiceTier = ""
	if len(b.tiers) == 1 {
		for name := range b.tiers {
			info.UpstreamServiceTier = name
		}
	}
	if snap := info.TieredBillingSnapshot; snap != nil {
		used := billingexpr.UsedVars(snap.ExprString)
		tokens := func(usage dto.RealtimeUsage) billingexpr.TokenParams {
			return BuildTieredTokenParams(&dto.Usage{
				PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens,
				PromptTokensDetails: usage.InputTokenDetails, CompletionTokenDetails: usage.OutputTokenDetails,
			}, false, used)
		}
		if len(b.tiers) <= 1 {
			_, quota, result := TryTieredSettle(info, tokens(b.RealtimeUsage))
			return quota, result
		}
		defer func() { info.UpstreamServiceTier = "" }()
		names := slices.Sorted(maps.Keys(b.tiers))
		if !billingexpr.UsesServiceTier(snap.ExprString) {
			// NOTE: Select the branch on session totals and charge its fixed term only once.
			groups := make([]billingexpr.PricedUsage, 0, len(names))
			for _, name := range names {
				info.UpstreamServiceTier = name
				groups = append(groups, info.PricedUsage(tokens(b.tiers[name].RealtimeUsage)))
			}
			info.UpstreamServiceTier = ""
			_, quota, result := settlePricedUsage(info, tokens(b.RealtimeUsage), groups)
			return quota, result
		}
		total := &billingexpr.TieredResult{MatchedTier: "mixed"}
		for _, name := range names {
			info.UpstreamServiceTier = name
			_, quota, result := TryTieredSettle(info, tokens(b.tiers[name].RealtimeUsage))
			if result == nil {
				// NOTE: On expression failure the fallback is the hold for the entire session.
				return quota, nil
			}
			total.Parts = append(total.Parts, result.Parts...)
			total.ActualQuotaBeforeGroup += result.ActualQuotaBeforeGroup
			total.ActualQuotaAfterGroup += quota
			total.CrossedTier = total.CrossedTier || result.CrossedTier
		}
		return total.ActualQuotaAfterGroup, total
	}
	if info.PriceData.UsePrice {
		return info.PriceData.GroupRatioInfo.PerCallQuota(info.PriceData.ModelPrice), nil
	}
	return b.quota, nil
}

func (b *RealtimeBilling) calculation(price types.PriceData) billingCalculation {
	calculation := standardCalculation(price)
	if price.UsePrice {
		calculation.Parts = []billingexpr.BillingPart{{FixedUSD: price.ModelPrice, Multiplier: 1}}
		calculation.UnroundedQuota = price.ModelPrice * calculation.QuotaPerUnit * calculation.GroupRatio
		return calculation
	}
	for _, name := range slices.Sorted(maps.Keys(b.tiers)) {
		bucket := b.tiers[name].calculation
		for _, part := range bucket.Parts {
			part.ServiceTier = name
			calculation.Parts = append(calculation.Parts, part)
		}
		calculation.UnroundedQuota += bucket.UnroundedQuota
	}
	return calculation
}

func (b *RealtimeBilling) applyLogTier(other map[string]any) {
	if b.requestedTier != "" {
		other["requested_service_tier"] = b.requestedTier
	}
	if len(b.tiers) > 1 {
		other["service_tier"] = "mixed"
		other["service_tier_mixed"] = true
		delete(other, "service_tier_ratio")
		delete(other, "service_tier_ratios")
		delete(other, "model_ratio")
		delete(other, "completion_ratio")
		delete(other, "audio_completion_ratio")
		delete(other, "cache_ratio")
		delete(other, "cache_creation_ratio")
	}
}
