package service

import (
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// TieredResultWrapper wraps billingexpr.TieredResult for use at the service layer.
type TieredResultWrapper = billingexpr.TieredResult

// BuildTieredTokenParams constructs billingexpr.TokenParams from a dto.Usage,
// normalizing P and C so they mean "tokens not separately priced by the
// expression". Sub-categories (cache, image, audio) are only subtracted
// when the expression references them via their own variable.
//
// GPT-format APIs report prompt_tokens / completion_tokens as totals that
// include all sub-categories (cache, image, audio). Claude-format APIs
// report them as text-only. This function normalizes to text-only when
// sub-categories are separately priced.
func BuildTieredTokenParams(usage *dto.Usage, promptExcludesCache bool, usedVars map[string]bool) billingexpr.TokenParams {
	p := float64(usage.PromptTokens)
	c := float64(usage.CompletionTokens)
	cr := float64(usage.PromptTokensDetails.CachedTokens)
	short, long := NormalizeCacheCreationSplit(usage.PromptTokensDetails.CachedCreationTokens, usage.ClaudeCacheCreation5mTokens, usage.ClaudeCacheCreation1hTokens)
	cc5m, cc1h := float64(short), float64(long)

	img := float64(usage.PromptTokensDetails.ImageTokens)
	ai := float64(usage.PromptTokensDetails.AudioTokens)
	imgO := float64(usage.CompletionTokenDetails.ImageTokens)
	ao := float64(usage.CompletionTokenDetails.AudioTokens)

	// len = total input context length for tier condition evaluation.
	// Non-Claude: prompt_tokens already includes everything.
	// Claude: input_tokens is text-only, so add cache read + cache creation.
	inputLen := p
	if promptExcludesCache {
		inputLen = p + cr + cc5m + cc1h
	}

	if !promptExcludesCache {
		if usedVars["cr"] {
			p -= cr
		}
		if usedVars["cc"] {
			p -= cc5m
		}
		if usedVars["cc1h"] {
			p -= cc1h
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["ai"] {
			if usedVars["cr"] {
				ai -= float64(cachedAudioTokens(usage.PromptTokensDetails))
			}
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}

	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	return billingexpr.TokenParams{
		P:    p,
		C:    c,
		Len:  inputLen,
		CR:   cr,
		CC:   cc5m,
		CC1h: cc1h,
		Img:  img,
		ImgO: imgO,
		AI:   ai,
		AO:   ao,
	}
}

func TryTieredTextSettle(info *relaycommon.RelayInfo, usage *dto.Usage) (bool, int, *billingexpr.TieredResult) {
	snap := info.TieredBillingSnapshot
	if snap == nil {
		return false, 0, nil
	}
	promptExcludesCache := usageSemanticFromUsage(info, usage) == "anthropic" && !claudePromptIncludesCache(info)
	params := BuildTieredTokenParams(usage, promptExcludesCache, billingexpr.UsedVars(snap.ExprString))
	return TryTieredSettle(info, params)
}

// TryTieredSettle checks if the request uses tiered_expr billing and, if so,
// computes the actual quota using the frozen BillingSnapshot. Returns:
//   - ok=true, quota, result  when tiered billing applies
//   - ok=false, 0, nil        when it doesn't (caller should fall through to existing logic)
func TryTieredSettle(relayInfo *relaycommon.RelayInfo, params billingexpr.TokenParams) (ok bool, quota int, result *billingexpr.TieredResult) {
	return settlePricedUsage(relayInfo, params, []billingexpr.PricedUsage{relayInfo.PricedUsage(params)})
}

func settlePricedUsage(relayInfo *relaycommon.RelayInfo, params billingexpr.TokenParams, usage []billingexpr.PricedUsage) (bool, int, *billingexpr.TieredResult) {
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil || snap.BillingMode != "tiered_expr" {
		return false, 0, nil
	}

	requestInput := billingexpr.RequestInput{}
	if relayInfo.BillingRequestInput != nil {
		requestInput = *relayInfo.BillingRequestInput
	}

	if tier := relayInfo.BillingServiceTier(); tier != nil {
		requestInput.ServiceTier = tier
	}
	tr, err := billingexpr.ComputePricedTieredQuota(snap, params, requestInput, usage)
	if err != nil {
		return true, tieredFallbackQuota(relayInfo), nil
	}

	return true, tr.ActualQuotaAfterGroup, &tr
}

func tieredFallbackQuota(info *relaycommon.RelayInfo) int {
	if info.FinalPreConsumedQuota > 0 {
		return info.FinalPreConsumedQuota
	}
	return info.TieredBillingSnapshot.EstimatedQuotaAfterGroup
}
