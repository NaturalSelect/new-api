package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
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
	quota int
}

func (b *RealtimeBilling) Consume(info *relaycommon.RelayInfo, usage *dto.RealtimeUsage, requestedTier string) error {
	u := *usage
	in, out := &u.InputTokenDetails, &u.OutputTokenDetails
	u.InputTokens = max(u.InputTokens, in.TextTokens+in.AudioTokens+in.ImageTokens)
	u.OutputTokens = max(u.OutputTokens, out.TextTokens+out.AudioTokens+out.ImageTokens)
	u.TotalTokens = max(u.TotalTokens, u.InputTokens+u.OutputTokens)
	normalizeAudioDetails(u.InputTokens, u.OutputTokens, in, out)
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

	quota := calculateAudioQuota(info.PriceData, info.TokenPricing(), tier.InputTokenDetails, tier.OutputTokenDetails)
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
		settle := func(usage dto.RealtimeUsage) (int, *billingexpr.TieredResult) {
			params := BuildTieredTokenParams(&dto.Usage{
				PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens,
				PromptTokensDetails: usage.InputTokenDetails, CompletionTokenDetails: usage.OutputTokenDetails,
			}, false, used)
			_, quota, result := TryTieredSettle(info, params)
			return quota, result
		}
		if len(b.tiers) <= 1 || !billingexpr.UsesServiceTier(snap.ExprString) {
			return settle(b.RealtimeUsage)
		}
		defer func() { info.UpstreamServiceTier = "" }()
		total := &billingexpr.TieredResult{MatchedTier: "mixed"}
		for name, tier := range b.tiers {
			info.UpstreamServiceTier = name
			quota, result := settle(tier.RealtimeUsage)
			if result == nil {
				// NOTE: On expression failure the fallback is the hold for the entire session.
				return quota, nil
			}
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
