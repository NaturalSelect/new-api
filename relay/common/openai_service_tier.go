package common

import (
	"cmp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (meta *ChannelMeta) passesRequestBody() bool {
	return meta.ChannelSetting.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled
}

func (info *RelayInfo) UsePassthroughModel(model string) bool {
	if info.IsChannelTest || !info.passesRequestBody() {
		return false
	}
	switch info.Request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.ClaudeRequest:
		if info.ChannelType == constant.ChannelTypeAzure {
			return false
		}
	case *dto.OpenAIResponsesRequest, *dto.OpenAIResponsesCompactionRequest:
	default:
		return false
	}
	// NOTE: URL and SDK routes still use the mapped model when forwarding an unmodified body.
	switch info.ChannelType {
	case constant.ChannelTypeGemini, constant.ChannelTypeVertexAi, constant.ChannelTypeAws,
		constant.ChannelCloudflare, constant.ChannelTypeBaidu, constant.ChannelTypeZhipu:
		return false
	case constant.ChannelTypeCustom:
		if strings.Contains(info.ChannelBaseUrl, "{model}") {
			return false
		}
	}
	info.IsModelMapped = false
	info.UpstreamModelName = model
	info.serviceTierModel = model
	return true
}

func (meta *ChannelMeta) AllowsServiceTier() bool {
	return meta.ChannelOtherSettings.AllowServiceTier || meta.passesRequestBody()
}

func (info *RelayInfo) RequestedServiceTier() string {
	var tier string
	switch req := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		tier = gjson.ParseBytes(req.ServiceTier).Str
		if tier == "" && info.ChannelMeta != nil && info.ChannelType == constant.ChannelTypePoeOpenAI {
			tier = gjson.GetBytes(req.ExtraBody, "service_tier").Str
		}
	case *dto.OpenAIResponsesRequest:
		tier = req.ServiceTier
	case *dto.ClaudeRequest:
		tier = req.ServiceTier
	case *dto.OpenAIResponsesCompactionRequest:
		if req.ServiceTier != nil {
			tier = *req.ServiceTier
		}
	}
	return ratio_setting.NormalizeServiceTier(tier)
}

func (info *RelayInfo) NeedsPricingPreview(c *gin.Context) bool {
	if info.RequestedServiceTier() != "" || info.requestedClaudeSpeed() != "" {
		return true
	}
	if req, ok := info.Request.(*dto.GeneralOpenAIRequest); ok && info.ChannelMeta == nil && len(req.ExtraBody) > 0 && common.GetContextKeyInt(c, constant.ContextKeyChannelType) == constant.ChannelTypePoeOpenAI {
		return true
	}
	overrides := common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride)
	if info.ChannelMeta != nil {
		overrides = info.ParamOverride
	}
	for key := range overrides {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "operations", "service_tier", "extra_body", "extra_body.service_tier", "speed":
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
		preview.UpstreamServiceTier = preview.RequestedServiceTier()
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
	case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest, *dto.OpenAIResponsesCompactionRequest, *dto.ClaudeRequest, *dto.GeminiChatRequest:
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
	body, err = info.applyChannelOverrides(body, BuildParamOverrideContext(info))
	if err == nil {
		info.CaptureUpstreamPricingTier(body)
	}
}

func (info *RelayInfo) applyChannelOverrides(body []byte, ctx map[string]any) ([]byte, error) {
	if info.ChannelType != constant.ChannelTypePoeOpenAI || !gjson.GetBytes(body, "messages").Exists() {
		return ApplyParamOverride(body, info.ParamOverride, ctx)
	}
	// NOTE: Poe mirrors chat parameters in extra_body. An override on either copy must also replace or delete the other.
	const top, nested = "service_tier", "extra_body.service_tier"
	before, mirror := gjson.GetBytes(body, top), gjson.GetBytes(body, nested)
	if before.Raw != mirror.Raw {
		target := nested
		if !before.Exists() {
			before, target = mirror, top
		}
		var err error
		body, err = sjson.SetRawBytes(body, target, []byte(before.Raw))
		if err != nil {
			return nil, err
		}
	}
	result, err := ApplyParamOverride(body, info.ParamOverride, ctx)
	if err != nil {
		return nil, err
	}
	tier, extra := gjson.GetBytes(result, top), gjson.GetBytes(result, nested)
	if tier.Raw == extra.Raw {
		return result, nil
	}
	target := nested
	if tier.Raw == before.Raw {
		tier, target = extra, top
	}
	if !tier.Exists() {
		return sjson.DeleteBytes(result, target)
	}
	return sjson.SetRawBytes(result, target, []byte(tier.Raw))
}

func (meta *ChannelMeta) setBillingServiceTier(tier string) {
	// NOTE: An empty forwarded tier must mask the original request in billing expressions.
	meta.UpstreamServiceTier = tier
	meta.serviceTierCaptured = true
}

func (info *RelayInfo) CaptureUpstreamPricingTier(body []byte) {
	var tier string
	if len(info.ParamOverride) > 0 || info.AllowsServiceTier() {
		tier = gjson.GetBytes(body, "service_tier").Str
		if tier == "" && info.ChannelType == constant.ChannelTypePoeOpenAI {
			tier = gjson.GetBytes(body, "extra_body.service_tier").Str
		}
	}
	info.setBillingServiceTier(ratio_setting.NormalizeServiceTier(tier))
	// NOTE: Streaming adapters may replace UpstreamModelName with a response snapshot after dispatch.
	info.serviceTierModel = info.UpstreamModelName
	if len(info.ParamOverride) > 0 {
		info.serviceTierModel = cmp.Or(gjson.GetBytes(body, "model").Str, info.serviceTierModel)
	}
	if info.usesClaudeSpeed() && (info.ChannelOtherSettings.AllowSpeed || len(info.ParamOverride) > 0) {
		info.UpstreamSpeed = ""
		info.RecordClaudeSpeed(gjson.GetBytes(body, "speed").Str)
	}
}

func (info *RelayInfo) billsByRequestServiceTier() bool {
	if info.ChannelType != constant.ChannelTypeOpenAI && info.ChannelType != constant.ChannelTypeCodex {
		return false
	}
	switch info.RelayMode {
	case relayconstant.RelayModeChatCompletions, relayconstant.RelayModeCompletions,
		relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		return true
	}
	return false
}

func (info *RelayInfo) RecordOpenAIServiceTier(tier string) {
	if info.ChannelMeta == nil || info.billsByRequestServiceTier() {
		return
	}
	if tier = ratio_setting.NormalizeServiceTier(tier); tier != "" {
		info.setBillingServiceTier(tier)
	}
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
	return info.serviceTierRate().Input
}

func (info *RelayInfo) serviceTierRate() ratio_setting.ServiceTierRate {
	if info.ChannelMeta == nil || info.UpstreamServiceTier == "" {
		return ratio_setting.UniformServiceTierRate(1)
	}
	rates := info.ServiceTierRates
	if rates == nil {
		rates = ratio_setting.CurrentServiceTierRates()
	}
	upstream := cmp.Or(info.serviceTierModel, info.UpstreamModelName)
	return rates.RateForModels(info.ChannelType, info.OriginModelName, upstream, info.UpstreamServiceTier, info.StartTime)
}

type TokenPricing struct {
	Speed float64
	Tier  ratio_setting.ServiceTierRate
}

func (info *RelayInfo) TokenPricing() TokenPricing {
	if info.ChannelMeta == nil || info.PriceData.UsePrice || info.TieredBillingSnapshot != nil {
		return TokenPricing{Speed: 1, Tier: ratio_setting.UniformServiceTierRate(1)}
	}
	speed := 1.0
	if info.usesClaudeSpeed() {
		model := cmp.Or(info.serviceTierModel, info.UpstreamModelName, info.OriginModelName)
		speed = ratio_setting.GetClaudeSpeedRatio(model, info.UpstreamSpeed)
	}
	return TokenPricing{Speed: speed, Tier: info.serviceTierRate()}
}

func (info *RelayInfo) TokenPriceMultiplier() float64 {
	p := info.TokenPricing()
	return scaleModelRatio(p.Tier.Input, p.Speed)
}

// NOTE: Logs express output and cache prices relative to the effective input price.
func (p TokenPricing) Effective(price types.PriceData) types.PriceData {
	t := p.Tier
	price.ModelRatio = scaleModelRatio(price.ModelRatio, scaleModelRatio(t.Input, p.Speed))
	if !t.Uniform() {
		relative := func(base, rate float64) float64 {
			return decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(rate)).Div(decimal.NewFromFloat(t.Input)).InexactFloat64()
		}
		price.CompletionRatio = relative(price.CompletionRatio, t.Output)
		price.AudioCompletionRatio = relative(price.AudioCompletionRatio, t.Output)
		price.CacheRatio = relative(price.CacheRatio, t.CacheRead)
		price.CacheCreationRatio = relative(price.CacheCreationRatio, t.CacheWrite)
		price.CacheCreation5mRatio = relative(price.CacheCreation5mRatio, t.CacheWrite)
		price.CacheCreation1hRatio = relative(price.CacheCreation1hRatio, t.CacheWrite)
	}
	return price
}

// NOTE: Charge absolute components before rounding, never the rounded relative ratios used for display.
func (p TokenPricing) TokenQuota(modelRatio float64, input, output, read, write decimal.Decimal) decimal.Decimal {
	t := p.Tier
	if t.Uniform() {
		return input.Add(output).Add(read).Add(write).Mul(decimal.NewFromFloat(t.Input)).
			Mul(decimal.NewFromFloat(modelRatio)).Mul(decimal.NewFromFloat(p.Speed))
	}
	return input.Mul(decimal.NewFromFloat(t.Input)).Add(output.Mul(decimal.NewFromFloat(t.Output))).
		Add(read.Mul(decimal.NewFromFloat(t.CacheRead))).Add(write.Mul(decimal.NewFromFloat(t.CacheWrite))).
		Mul(decimal.NewFromFloat(modelRatio)).Mul(decimal.NewFromFloat(p.Speed))
}
