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
	"github.com/tidwall/sjson"
)

func (meta *ChannelMeta) passesRequestBody() bool {
	return meta.ChannelSetting.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled
}

func (info *RelayInfo) requestedServiceTier() string {
	switch req := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		return common.JsonRawMessageToString(req.ServiceTier)
	case *dto.OpenAIResponsesRequest:
		return req.ServiceTier
	case *dto.ClaudeRequest:
		return req.ServiceTier
	case *dto.OpenAIResponsesCompactionRequest:
		if req.ServiceTier != nil {
			return *req.ServiceTier
		}
	}
	return ""
}

func (info *RelayInfo) NeedsPricingPreview(c *gin.Context) bool {
	if info.requestedServiceTier() != "" || info.requestedClaudeSpeed() != "" {
		return true
	}
	overrides := common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride)
	if info.ChannelMeta != nil {
		overrides = info.ParamOverride
	}
	for key := range overrides {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "operations", "service_tier", "speed":
			return true
		}
	}
	return false
}

// NOTE: Estimation must not mutate the request, channel attempt, header overrides or audit trail.
func (info *RelayInfo) PricingPreview(c *gin.Context) *RelayInfo {
	if info.ServiceTierRates == nil {
		info.ServiceTierRates = ratio_setting.CurrentServiceTierRates()
	}
	preview := *info
	if info.ChannelMeta == nil {
		preview.ChannelMeta = channelMetaFromContext(c)
	} else {
		meta := *info.ChannelMeta
		preview.ChannelMeta = &meta
	}
	preview.UpstreamModelName = cmp.Or(preview.UpstreamModelName, info.OriginModelName)
	preview.UpstreamServiceTier, preview.UpstreamSpeed, preview.serviceTierModel = "", "", ""
	passThrough := preview.passesRequestBody()
	if preview.ChannelOtherSettings.AllowServiceTier || passThrough {
		preview.RecordOpenAIServiceTier(info.requestedServiceTier())
	}
	if preview.ChannelOtherSettings.AllowSpeed || passThrough {
		preview.RecordClaudeSpeed(info.requestedClaudeSpeed())
	}
	preview.serviceTierCaptured = info.Request != nil
	return &preview
}

func (info *RelayInfo) EstimatePricingOverride() {
	if len(info.ParamOverride) == 0 || info.passesRequestBody() {
		return
	}
	switch info.Request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest, *dto.OpenAIResponsesCompactionRequest, *dto.ClaudeRequest:
	default:
		return
	}
	body, err := common.Marshal(info.Request)
	if err != nil {
		return
	}
	body, err = sjson.SetBytes(body, "model", info.UpstreamModelName)
	if err != nil {
		return
	}
	body, err = RemoveDisabledFields(body, info.ChannelOtherSettings, false)
	if err != nil {
		return
	}
	// NOTE: Only the actual relay can return override errors against the converted request.
	body, err = ApplyParamOverride(body, info.ParamOverride, BuildParamOverrideContext(info))
	if err == nil {
		info.CaptureUpstreamPricingTier(body)
	}
}

func (info *RelayInfo) CaptureUpstreamPricingTier(body []byte) {
	info.serviceTierCaptured = true
	info.UpstreamServiceTier = ""
	if info.ChannelOtherSettings.AllowServiceTier || len(info.ParamOverride) > 0 || info.passesRequestBody() {
		info.RecordOpenAIServiceTier(gjson.GetBytes(body, "service_tier").Str)
	}
	if len(info.ParamOverride) > 0 {
		info.serviceTierModel = gjson.GetBytes(body, "model").Str
	}
	if info.usesClaudeSpeed() && (info.ChannelOtherSettings.AllowSpeed || len(info.ParamOverride) > 0) {
		info.UpstreamSpeed = ""
		info.RecordClaudeSpeed(gjson.GetBytes(body, "speed").Str)
	}
}

func (info *RelayInfo) RecordOpenAIServiceTier(tier string) {
	tier = ratio_setting.NormalizeServiceTier(tier)
	if info.ChannelMeta == nil || tier == "" {
		return
	}
	// NOTE: A valid response tier supersedes the request, including a downgrade to default.
	info.UpstreamServiceTier = tier
	info.serviceTierCaptured = true
}

func (info *RelayInfo) BillingServiceTier() *string {
	if info.ChannelMeta == nil || (!info.serviceTierCaptured && info.UpstreamServiceTier == "") {
		return nil
	}
	tier := info.UpstreamServiceTier
	return &tier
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

func (info *RelayInfo) ServiceTierRatio() float64 {
	if info.ChannelMeta == nil || info.UpstreamServiceTier == "" {
		return 1
	}
	rates := info.ServiceTierRates
	if rates == nil {
		rates = ratio_setting.CurrentServiceTierRates()
	}
	model := cmp.Or(info.serviceTierModel, info.UpstreamModelName, info.OriginModelName)
	return rates.Ratio(info.ChannelType, model, info.UpstreamServiceTier, info.StartTime)
}

func (info *RelayInfo) TokenPriceRatios() (speed, tier float64) {
	if info.ChannelMeta == nil || info.PriceData.UsePrice || info.TieredBillingSnapshot != nil {
		return 1, 1
	}
	speed = 1
	if info.usesClaudeSpeed() {
		model := cmp.Or(info.UpstreamModelName, info.OriginModelName)
		speed = ratio_setting.GetClaudeSpeedRatio(model, info.UpstreamSpeed)
	}
	return speed, info.ServiceTierRatio()
}

func (info *RelayInfo) TokenPriceMultiplier() float64 {
	speed, tier := info.TokenPriceRatios()
	if speed == 1 {
		return tier
	}
	return scaleModelRatio(speed, tier)
}
