package common

import (
	"cmp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
)

func (meta *ChannelMeta) usesOpenAIServiceTiers() bool {
	return meta != nil && (meta.ChannelType == constant.ChannelTypeOpenAI || meta.ChannelType == constant.ChannelTypeCodex)
}

func (meta *ChannelMeta) passesRequestBody() bool {
	return meta.ChannelSetting.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled
}

func (info *RelayInfo) requestedOpenAIServiceTier() string {
	switch req := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		return common.JsonRawMessageToString(req.ServiceTier)
	case *dto.OpenAIResponsesRequest:
		return req.ServiceTier
	}
	return ""
}

func (info *RelayInfo) EstimatedModelRatio(c *gin.Context, baseRatio float64) float64 {
	tier := info.requestedOpenAIServiceTier()
	speed := info.requestedClaudeSpeed()
	if tier == "" && speed == "" {
		return baseRatio
	}
	// NOTE: Pre-consumption runs before the first channel attempt is initialized.
	meta := info.ChannelMeta
	if meta == nil {
		meta = channelMetaFromContext(c)
	}
	model := cmp.Or(meta.UpstreamModelName, info.OriginModelName)
	switch {
	case meta.usesClaudeSpeed() && (meta.ChannelOtherSettings.AllowSpeed || meta.passesRequestBody()):
		return scaleModelRatio(baseRatio, ratio_setting.GetClaudeSpeedRatio(model, speed))
	case meta.usesOpenAIServiceTiers() && (meta.ChannelOtherSettings.AllowServiceTier || meta.passesRequestBody()):
		return scaleModelRatio(baseRatio, ratio_setting.GetOpenAIServiceTierRatio(model, tier, info.StartTime))
	}
	return baseRatio
}

// NOTE: Overrides can add or remove the pricing field after channel filtering.
func (info *RelayInfo) CaptureUpstreamPricingTier(body []byte) {
	switch {
	case info.usesClaudeSpeed() && (info.ChannelOtherSettings.AllowSpeed || len(info.ParamOverride) > 0):
		info.RecordClaudeSpeed(gjson.GetBytes(body, "speed").Str)
	case info.usesOpenAIServiceTiers() && (info.ChannelOtherSettings.AllowServiceTier || len(info.ParamOverride) > 0):
		info.RecordOpenAIServiceTier(gjson.GetBytes(body, "service_tier").Str)
	}
}

func (info *RelayInfo) RecordOpenAIServiceTier(tier string) {
	if tier == "" || !info.usesOpenAIServiceTiers() {
		return
	}
	// NOTE: A non-empty response tier supersedes the request, including a downgrade to default.
	tier = strings.ToLower(strings.TrimSpace(tier))
	switch tier {
	case "fast", "priority", "ultrafast", "default", "auto", "flex":
		info.UpstreamServiceTier = tier
	default:
		info.UpstreamServiceTier = ""
	}
}

func (info *RelayInfo) EffectiveModelRatio() float64 {
	return scaleModelRatio(info.PriceData.ModelRatio, info.TokenPriceMultiplier())
}

func scaleModelRatio(base, multiplier float64) float64 {
	if multiplier == 1 {
		return base
	}
	// NOTE: A binary product such as 0.7 * 3 can push a half-unit charge below the rounding threshold.
	return decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(multiplier)).InexactFloat64()
}

func (info *RelayInfo) TokenPriceMultiplier() float64 {
	if info.ChannelMeta == nil || info.PriceData.UsePrice || info.TieredBillingSnapshot != nil {
		return 1
	}
	model := cmp.Or(info.UpstreamModelName, info.OriginModelName)
	switch {
	case info.usesClaudeSpeed():
		return ratio_setting.GetClaudeSpeedRatio(model, info.UpstreamSpeed)
	case info.usesOpenAIServiceTiers():
		return ratio_setting.GetOpenAIServiceTierRatio(model, info.UpstreamServiceTier, info.StartTime)
	}
	return 1
}
