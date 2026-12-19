package common

import (
	"cmp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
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
	model := cmp.Or(info.serviceTierModel, info.UpstreamModelName, info.OriginModelName)
	return rates.Rate(info.ChannelType, model, info.UpstreamServiceTier, info.StartTime)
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
		model := cmp.Or(info.UpstreamModelName, info.OriginModelName)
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
		ratio := scaleModelRatio(modelRatio, scaleModelRatio(t.Input, p.Speed))
		return input.Add(output).Add(read).Add(write).Mul(decimal.NewFromFloat(ratio))
	}
	return input.Mul(decimal.NewFromFloat(t.Input)).Add(output.Mul(decimal.NewFromFloat(t.Output))).
		Add(read.Mul(decimal.NewFromFloat(t.CacheRead))).Add(write.Mul(decimal.NewFromFloat(t.CacheWrite))).
		Mul(decimal.NewFromFloat(modelRatio)).Mul(decimal.NewFromFloat(p.Speed))
}
