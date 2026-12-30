package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type textQuotaSummary struct {
	PromptTokens                 int
	CompletionTokens             int
	TotalTokens                  int
	CacheTokens                  int
	CacheCreationTokens          int
	CacheCreationTokens5m        int
	CacheCreationTokens1h        int
	ImageTokens                  int
	AudioTokens                  int
	ModelName                    string
	TokenName                    string
	CompletionRatio              float64
	CacheRatio                   float64
	ImageRatio                   float64
	ModelRatio                   float64
	GroupRatio                   float64
	ModelPrice                   float64
	CacheCreationRatio           float64
	CacheCreationRatio5m         float64
	CacheCreationRatio1h         float64
	Quota                        int
	Calculation                  billingCalculation
	IsClaudeUsageSemantic        bool
	UsageSemantic                string
	WebSearchPrice               float64
	WebSearchCallCount           int
	ClaudeWebSearchPrice         float64
	ClaudeWebSearchCallCount     int
	FileSearchPrice              float64
	FileSearchCallCount          int
	AudioInputPrice              float64
	AudioInputQuota              decimal.Decimal
	ImageGenerationCallPrice     float64
	ImageGenerationCallCount     int
	ImageGenerationPartialImages int
	SvgAuthoringQuota            decimal.Decimal
	ToolCallSurchargeQuota       decimal.Decimal
}

func cacheWriteTokensTotal(summary textQuotaSummary) int {
	if summary.CacheCreationTokens5m > 0 || summary.CacheCreationTokens1h > 0 {
		splitCacheWriteTokens := summary.CacheCreationTokens5m + summary.CacheCreationTokens1h
		if summary.CacheCreationTokens > splitCacheWriteTokens {
			return summary.CacheCreationTokens
		}
		return splitCacheWriteTokens
	}
	return summary.CacheCreationTokens
}

func isLegacyClaudeDerivedOpenAIUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if relayInfo == nil || usage == nil {
		return false
	}
	if relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return false
	}
	if usage.UsageSource != "" || usage.UsageSemantic != "" {
		return false
	}
	return usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0
}

func calculateTextToolCallSurcharge(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, summary *textQuotaSummary) decimal.Decimal {
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)

	var surcharge decimal.Decimal

	if relayInfo.ResponsesUsageInfo != nil {
		if webSearchTool, exists := relayInfo.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview]; exists && webSearchTool.CallCount > 0 {
			summary.WebSearchCallCount = webSearchTool.CallCount
			summary.WebSearchPrice = operation_setting.GetToolPriceForModel("web_search_preview", summary.ModelName)
			surcharge = surcharge.Add(decimal.NewFromFloat(summary.WebSearchPrice).
				Mul(decimal.NewFromInt(int64(webSearchTool.CallCount))).
				Div(decimal.NewFromInt(1000)).
				Mul(dGroupRatio).
				Mul(dQuotaPerUnit))
		}
	} else if strings.HasSuffix(summary.ModelName, "search-preview") {
		summary.WebSearchCallCount = 1
		summary.WebSearchPrice = operation_setting.GetToolPriceForModel("web_search_preview", summary.ModelName)
		surcharge = surcharge.Add(decimal.NewFromFloat(summary.WebSearchPrice).
			Div(decimal.NewFromInt(1000)).
			Mul(dGroupRatio).
			Mul(dQuotaPerUnit))
	}

	summary.ClaudeWebSearchCallCount = ctx.GetInt("claude_web_search_requests")
	if summary.ClaudeWebSearchCallCount > 0 {
		summary.ClaudeWebSearchPrice = operation_setting.GetToolPrice("web_search")
		surcharge = surcharge.Add(decimal.NewFromFloat(summary.ClaudeWebSearchPrice).
			Div(decimal.NewFromInt(1000)).
			Mul(dGroupRatio).
			Mul(dQuotaPerUnit).
			Mul(decimal.NewFromInt(int64(summary.ClaudeWebSearchCallCount))))
	}

	if relayInfo.ResponsesUsageInfo != nil {
		if fileSearchTool, exists := relayInfo.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolFileSearch]; exists && fileSearchTool.CallCount > 0 {
			summary.FileSearchCallCount = fileSearchTool.CallCount
			summary.FileSearchPrice = operation_setting.GetToolPrice("file_search")
			surcharge = surcharge.Add(decimal.NewFromFloat(summary.FileSearchPrice).
				Mul(decimal.NewFromInt(int64(fileSearchTool.CallCount))).
				Div(decimal.NewFromInt(1000)).
				Mul(dGroupRatio).
				Mul(dQuotaPerUnit))
		}
	}

	surcharge = surcharge.Add(calculateImageGenerationSurcharge(ctx, relayInfo, summary))

	return surcharge
}

func calculateImageGenerationSurcharge(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, summary *textQuotaSummary) decimal.Decimal {
	imageUsage := relayInfo.ImageGenerationUsage
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)

	summary.ImageGenerationCallCount = len(imageUsage.ToolCalls)
	summary.ImageGenerationPartialImages = imageUsage.PartialImages

	callPrice := decimal.NewFromInt(int64(imageUsage.PartialImages)).
		Mul(decimal.NewFromFloat(operation_setting.GPTImage1PartialImagePrice))
	for _, call := range imageUsage.ToolCalls {
		callPrice = callPrice.Add(decimal.NewFromFloat(operation_setting.GetGPTImage1PriceOnceCall(call.Quality, call.Size)))
	}
	summary.ImageGenerationCallPrice = callPrice.InexactFloat64()
	surcharge := callPrice.Mul(dGroupRatio).Mul(decimal.NewFromFloat(common.QuotaPerUnit))

	for _, svgUsage := range imageUsage.SvgUsages {
		svgQuota, ok := svgAuthoringQuota(svgUsage, dGroupRatio)
		if !ok {
			logger.LogError(ctx, fmt.Sprintf("svg authoring model %q has no model ratio, svg authoring tokens are not billed", svgUsage.Model))
			continue
		}
		summary.SvgAuthoringQuota = summary.SvgAuthoringQuota.Add(svgQuota)
	}
	return surcharge.Add(summary.SvgAuthoringQuota)
}

// NOTE: The SVG author model is billed at its own ratios; output tokens already include reasoning tokens.
func svgAuthoringQuota(svgUsage dto.ImageSvgUsage, groupRatio decimal.Decimal) (decimal.Decimal, bool) {
	modelRatio, ok, _ := ratio_setting.GetModelRatio(svgUsage.Model)
	if !ok {
		return decimal.Zero, false
	}
	completionRatio := ratio_setting.GetCompletionRatio(svgUsage.Model)
	tokens := decimal.NewFromInt(int64(svgUsage.InputTokens)).
		Add(decimal.NewFromInt(int64(svgUsage.OutputTokens)).Mul(decimal.NewFromFloat(completionRatio)))
	return tokens.Mul(decimal.NewFromFloat(modelRatio)).Mul(groupRatio), true
}

func composeTieredTextQuota(relayInfo *relaycommon.RelayInfo, summary textQuotaSummary, tieredQuota int, tieredResult *billingexpr.TieredResult) int {
	if summary.ToolCallSurchargeQuota.IsZero() {
		return tieredQuota
	}

	if tieredResult != nil {
		if snap := relayInfo.TieredBillingSnapshot; snap != nil {
			return int(decimal.NewFromFloat(tieredResult.ActualQuotaBeforeGroup).
				Mul(decimal.NewFromFloat(snap.GroupRatio)).
				Add(summary.ToolCallSurchargeQuota).
				Round(0).
				IntPart())
		}
	}

	return tieredQuota + int(summary.ToolCallSurchargeQuota.Round(0).IntPart())
}

func CalculateTextQuota(ctx *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) int {
	return calculateTextQuotaSummary(ctx, info, usage).Quota
}

func calculateTextQuotaSummary(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage) textQuotaSummary {
	pricing := relayInfo.TokenPricing()
	price := pricing.Effective(relayInfo.PriceData)
	summary := textQuotaSummary{
		ModelName:            relayInfo.OriginModelName,
		TokenName:            ctx.GetString("token_name"),
		CompletionRatio:      price.CompletionRatio,
		CacheRatio:           price.CacheRatio,
		ImageRatio:           price.ImageRatio,
		ModelRatio:           price.ModelRatio,
		GroupRatio:           relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		ModelPrice:           relayInfo.PriceData.ModelPrice,
		CacheCreationRatio:   price.CacheCreationRatio,
		CacheCreationRatio5m: price.CacheCreation5mRatio,
		CacheCreationRatio1h: price.CacheCreation1hRatio,
		UsageSemantic:        usageSemanticFromUsage(relayInfo, usage),
	}
	summary.IsClaudeUsageSemantic = summary.UsageSemantic == "anthropic"

	if usage == nil {
		usage = &dto.Usage{
			PromptTokens:     relayInfo.GetEstimatePromptTokens(),
			CompletionTokens: 0,
			TotalTokens:      relayInfo.GetEstimatePromptTokens(),
		}
	}

	summary.PromptTokens = usage.PromptTokens
	summary.CompletionTokens = usage.CompletionTokens
	summary.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	summary.CacheTokens = usage.PromptTokensDetails.CachedTokens
	summary.CacheCreationTokens = usage.PromptTokensDetails.CachedCreationTokens
	summary.CacheCreationTokens5m = usage.ClaudeCacheCreation5mTokens
	summary.CacheCreationTokens1h = usage.ClaudeCacheCreation1hTokens
	summary.ImageTokens = usage.PromptTokensDetails.ImageTokens
	summary.AudioTokens = usage.PromptTokensDetails.AudioTokens
	legacyClaudeDerived := isLegacyClaudeDerivedOpenAIUsage(relayInfo, usage)

	if summary.IsClaudeUsageSemantic && claudePromptIncludesCache(relayInfo) {
		summary.PromptTokens -= summary.CacheTokens
		isUsingCustomSettings := relayInfo.PriceData.UsePrice || hasCustomModelRatio(summary.ModelName, relayInfo.PriceData.ModelRatio)
		if summary.CacheCreationTokens == 0 && price.CacheCreationRatio != 1 && usage.Cost != 0 && !isUsingCustomSettings {
			maybeCacheCreationTokens := CalcOpenRouterCacheCreateTokens(*usage, price)
			if maybeCacheCreationTokens >= 0 && summary.PromptTokens >= maybeCacheCreationTokens {
				summary.CacheCreationTokens = maybeCacheCreationTokens
			}
		}
		summary.PromptTokens -= cacheWriteTokensTotal(summary)
	} else if summary.IsClaudeUsageSemantic {
		summary.TotalTokens += summary.CacheTokens + cacheWriteTokensTotal(summary)
	}

	base := relayInfo.PriceData
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	ratio := decimal.NewFromFloat(summary.ModelRatio).Mul(dGroupRatio)
	summary.ToolCallSurchargeQuota = calculateTextToolCallSurcharge(ctx, relayInfo, &summary)

	calculation := standardCalculation(base)
	var quota decimal.Decimal
	if base.UsePrice {
		quota = decimal.NewFromFloat(summary.ModelPrice).Mul(dQuotaPerUnit).Mul(dGroupRatio)
		calculation.Parts = []billingexpr.BillingPart{{FixedUSD: summary.ModelPrice, Multiplier: 1}}
	} else {
		input := summary.PromptTokens - summary.ImageTokens
		write := summary.CacheCreationTokens
		short, long := summary.CacheCreationTokens5m, summary.CacheCreationTokens1h
		if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
			input -= summary.CacheTokens + write
			short, long = 0, 0
		} else {
			write = max(0, write-short-long)
		}
		if summary.AudioTokens != 0 && relayInfo.TieredBillingSnapshot == nil {
			if basePrice := operation_setting.GetGeminiInputAudioPricePerMillionTokens(summary.ModelName); basePrice > 0 {
				input -= summary.AudioTokens
				audioPrice := decimal.NewFromFloat(basePrice).Mul(decimal.NewFromFloat(pricing.Tier.Input))
				summary.AudioInputPrice = audioPrice.InexactFloat64()
				summary.AudioInputQuota = audioPrice.Shift(-6).Mul(decimal.NewFromInt(int64(summary.AudioTokens))).Mul(dGroupRatio).Mul(dQuotaPerUnit)
				calculation.Parts = append(calculation.Parts, billingexpr.BillingPart{Multiplier: 1, Terms: []billingexpr.BillingTerm{
					{Key: "ai", Tokens: float64(summary.AudioTokens), Price: basePrice, Ratio: pricing.Tier.Input},
				}})
			}
		}
		charges := newTokenCharges(base, pricing)
		charges.add("p", input, decimal.NewFromInt(1))
		charges.add("c", summary.CompletionTokens, decimal.NewFromFloat(base.CompletionRatio))
		charges.add("cr", summary.CacheTokens, decimal.NewFromFloat(base.CacheRatio))
		charges.add("cc", write, decimal.NewFromFloat(base.CacheCreationRatio))
		charges.add("cc5m", short, decimal.NewFromFloat(base.CacheCreation5mRatio))
		charges.add("cc1h", long, decimal.NewFromFloat(base.CacheCreation1hRatio))
		charges.add("img", summary.ImageTokens, decimal.NewFromFloat(base.ImageRatio))
		calculation.Parts = append(calculation.Parts, charges.part)
		quota = charges.quota().Mul(dGroupRatio).Add(summary.AudioInputQuota)
	}
	calculation.FeesQuota = summary.ToolCallSurchargeQuota.InexactFloat64()
	quota = quota.Add(summary.ToolCallSurchargeQuota)
	if len(base.OtherRatios) > 0 {
		factor := decimal.NewFromInt(1)
		for _, value := range base.OtherRatios {
			factor = factor.Mul(decimal.NewFromFloat(value))
		}
		calculation.OtherRatio = factor.InexactFloat64()
		quota = quota.Mul(factor)
	}
	calculation.UnroundedQuota = quota.InexactFloat64()
	summary.Calculation = calculation
	if !base.UsePrice && !ratio.IsZero() && quota.LessThanOrEqual(decimal.Zero) {
		quota = decimal.NewFromInt(1)
	}
	summary.Quota = int(quota.Round(0).IntPart())

	if summary.TotalTokens == 0 {
		summary.Quota = 0
	} else if !ratio.IsZero() && summary.Quota == 0 {
		summary.Quota = 1
	}

	return summary
}

// NOTE: OpenRouter reports total prompt tokens even when the client sends a raw Claude request.
func claudePromptIncludesCache(info *relaycommon.RelayInfo) bool {
	return info.ChannelMeta != nil && info.ChannelType == constant.ChannelTypeOpenRouter
}

func usageSemanticFromUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) string {
	if usage != nil && usage.UsageSemantic != "" {
		return usage.UsageSemantic
	}
	if relayInfo != nil && relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return "anthropic"
	}
	return "openai"
}

func PostTextConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent []string) {
	useTimeMs := relayInfo.ElapsedMs()
	originUsage := usage
	if usage == nil {
		extraContent = append(extraContent, "上游无计费信息")
	}
	if originUsage != nil {
		ObserveChannelAffinityUsageCacheByRelayFormat(ctx, usage, relayInfo.GetFinalRequestRelayFormat())
	}

	adminRejectReason := common.GetContextKeyString(ctx, constant.ContextKeyAdminRejectReason)
	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// NOTE: Poe channels do not charge internal quota; actual cost is tracked
	// via the PoeLog module (synced from the Poe usage API). When PoeLog sync
	// and its sync-to-consume-log option are both enabled, the synced entries
	// become the consume log, so only then zero out the internal quota — real
	// token counts are still recorded in the standard prompt_tokens/
	// completion_tokens columns so the dashboard token distribution works
	// correctly (including free models whose tokens are not available from
	// the Poe usage API).
	isPoeChannel := relayInfo.ChannelType == constant.ChannelTypePoeOpenAI ||
		relayInfo.ChannelType == constant.ChannelTypePoeAnthropic
	isPoeLogEnabled := isPoeChannel &&
		operation_setting.IsPoeLogSyncEnabled() &&
		operation_setting.IsPoeLogSyncToConsumeLogEnabled()
	if isPoeLogEnabled {
		summary.Quota = 0
		// NOTE: keep TotalTokens as-is; if it is 0 (free model with no usage),
		// the downstream "no billing info" branch will fire, which is fine.
	}

	var tieredResult *billingexpr.TieredResult
	tieredBillingApplied := false
	if originUsage != nil && !isPoeLogEnabled {
		if ok, tieredQuota, tieredRes := TryTieredTextSettle(relayInfo, usage); ok {
			tieredBillingApplied = true
			tieredResult = tieredRes
			summary.Quota = composeTieredTextQuota(relayInfo, summary, tieredQuota, tieredRes)
		}
	}

	if summary.WebSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Web Search 调用 %d 次，调用花费 %s", summary.WebSearchCallCount, decimal.NewFromFloat(summary.WebSearchPrice).Mul(decimal.NewFromInt(int64(summary.WebSearchCallCount))).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).String()))
	}
	if summary.ClaudeWebSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Claude Web Search 调用 %d 次，调用花费 %s", summary.ClaudeWebSearchCallCount, decimal.NewFromFloat(summary.ClaudeWebSearchPrice).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Mul(decimal.NewFromInt(int64(summary.ClaudeWebSearchCallCount))).String()))
	}
	if summary.FileSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("File Search 调用 %d 次，调用花费 %s", summary.FileSearchCallCount, decimal.NewFromFloat(summary.FileSearchPrice).Mul(decimal.NewFromInt(int64(summary.FileSearchCallCount))).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).String()))
	}
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Audio Input 花费 %s", summary.AudioInputQuota.String()))
	}
	if summary.ImageGenerationCallPrice > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Image Generation Call %d 次，预览图 %d 张，花费 %s", summary.ImageGenerationCallCount, summary.ImageGenerationPartialImages, decimal.NewFromFloat(summary.ImageGenerationCallPrice).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).String()))
	}
	if summary.SvgAuthoringQuota.IsPositive() {
		extraContent = append(extraContent, fmt.Sprintf("SVG 生成 花费 %s", summary.SvgAuthoringQuota.String()))
	}

	if summary.TotalTokens == 0 {
		extraContent = append(extraContent, "上游没有返回计费信息，无法扣费（可能是上游超时）")
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, summary.ModelName, relayInfo.FinalPreConsumedQuota))
	} else {
		model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, summary.Quota)
		model.UpdateChannelUsedQuota(relayInfo.ChannelId, summary.Quota)
	}

	if err := SettleBilling(ctx, relayInfo, summary.Quota); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
	}

	logModel := summary.ModelName
	if strings.HasPrefix(logModel, "gpt-4-gizmo") {
		logModel = "gpt-4-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}
	if strings.HasPrefix(logModel, "gpt-4o-gizmo") {
		logModel = "gpt-4o-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}

	logContent := strings.Join(extraContent, ", ")
	var other map[string]interface{}
	if summary.IsClaudeUsageSemantic {
		other = GenerateClaudeOtherInfo(ctx, relayInfo,
			summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio,
			summary.CacheTokens, summary.CacheRatio,
			summary.CacheCreationTokens, summary.CacheCreationRatio,
			summary.CacheCreationTokens5m, summary.CacheCreationRatio5m,
			summary.CacheCreationTokens1h, summary.CacheCreationRatio1h,
			summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
		other["usage_semantic"] = "anthropic"
	} else {
		other = GenerateTextOtherInfo(ctx, relayInfo, summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio, summary.CacheTokens, summary.CacheRatio, summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	}
	if adminRejectReason != "" {
		other["reject_reason"] = adminRejectReason
	}
	if summary.ImageTokens != 0 {
		other["image"] = true
		other["image_ratio"] = summary.ImageRatio
		other["image_output"] = summary.ImageTokens
	}
	if summary.WebSearchCallCount > 0 {
		other["web_search"] = true
		other["web_search_call_count"] = summary.WebSearchCallCount
		other["web_search_price"] = summary.WebSearchPrice
	} else if summary.ClaudeWebSearchCallCount > 0 {
		other["web_search"] = true
		other["web_search_call_count"] = summary.ClaudeWebSearchCallCount
		other["web_search_price"] = summary.ClaudeWebSearchPrice
	}
	if summary.FileSearchCallCount > 0 {
		other["file_search"] = true
		other["file_search_call_count"] = summary.FileSearchCallCount
		other["file_search_price"] = summary.FileSearchPrice
	}
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		other["audio_input_seperate_price"] = true
		other["audio_input_token_count"] = summary.AudioTokens
		other["audio_input_price"] = summary.AudioInputPrice
	}
	if summary.ImageGenerationCallPrice > 0 {
		other["image_generation_call"] = true
		other["image_generation_call_price"] = summary.ImageGenerationCallPrice
		other["image_generation_call_count"] = summary.ImageGenerationCallCount
		other["image_generation_partial_images"] = summary.ImageGenerationPartialImages
	}
	if summary.SvgAuthoringQuota.IsPositive() {
		other["svg_authoring_quota"] = summary.SvgAuthoringQuota.InexactFloat64()
	}
	if summary.CacheCreationTokens > 0 {
		other["cache_creation_tokens"] = summary.CacheCreationTokens
		other["cache_creation_ratio"] = summary.CacheCreationRatio
	}
	if summary.CacheCreationTokens5m > 0 {
		other["cache_creation_tokens_5m"] = summary.CacheCreationTokens5m
		other["cache_creation_ratio_5m"] = summary.CacheCreationRatio5m
	}
	if summary.CacheCreationTokens1h > 0 {
		other["cache_creation_tokens_1h"] = summary.CacheCreationTokens1h
		other["cache_creation_ratio_1h"] = summary.CacheCreationRatio1h
	}
	cacheWriteTokens := cacheWriteTokensTotal(summary)
	if cacheWriteTokens > 0 {
		// cache_write_tokens: normalized cache creation total for UI display.
		// If split 5m/1h values are present, this is their sum; otherwise it falls back
		// to cache_creation_tokens.
		other["cache_write_tokens"] = cacheWriteTokens
	}
	if relayInfo.GetFinalRequestRelayFormat() != types.RelayFormatClaude && usage != nil && usage.UsageSource != "" && usage.InputTokens > 0 {
		// input_tokens_total: explicit normalized total input used by the usage log UI.
		// Only write this field when upstream/current conversion has already provided a
		// reliable total input value and tagged the usage source. Do not infer it from
		// prompt/cache fields here, otherwise old upstream payloads may be double-counted.
		other["input_tokens_total"] = usage.InputTokens
	}
	if tieredBillingApplied {
		injectTieredBillingInfo(other, relayInfo, tieredResult, summary.ToolCallSurchargeQuota)
	} else if !isPoeLogEnabled && summary.TotalTokens > 0 {
		other["billing_calculation"] = summary.Calculation
	}
	if isPoeLogEnabled {
		other["billing_source"] = "poe_log"
	}

	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     summary.PromptTokens,
		CompletionTokens: summary.CompletionTokens,
		ModelName:        logModel,
		TokenName:        summary.TokenName,
		Quota:            summary.Quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeMs:        useTimeMs,
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
	gopool.Go(func() {
		perfmetrics.RecordRelaySample(relayInfo, true, int64(summary.CompletionTokens))
	})
}
