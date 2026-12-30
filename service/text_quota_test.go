package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestServiceTierMappedBilling(t *testing.T) {
	ctx := newLogInfoContext(nil)
	rates, err := ratio_setting.ParseServiceTierRates(`{"local-gpt":{"priority":{"input":3,"output":4},"auto":1.5},"gpt-6.3-astra":{"flex":0.5}}`)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{
		OriginModelName: "local-gpt", ServiceTierRates: rates,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true}},
		PriceData:   types.PriceData{ModelRatio: 1, CompletionRatio: 2, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
	usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 5}
	for _, tc := range []struct {
		body     string
		reported string
		quota    int
	}{
		{`{"service_tier":"priority"}`, "flex", 70},
		{`{"service_tier":"flex"}`, "priority", 10},
		{`{"service_tier":"default"}`, "priority", 20},
		{`{"service_tier":"auto"}`, "priority", 30},
		{`{}`, "priority", 20},
	} {
		info.UpstreamModelName = "gpt-6.3-astra"
		info.CaptureUpstreamPricingTier([]byte(tc.body))
		info.UpstreamModelName = "response-snapshot"
		info.RecordOpenAIServiceTier(tc.reported)
		require.Equal(t, tc.quota, CalculateTextQuota(ctx, info, usage), tc.body)
	}
}

func TestServiceTierGeminiAudioInput(t *testing.T) {
	ctx := newLogInfoContext(nil)
	rates, err := ratio_setting.ParseServiceTierRates(`{"gemini-2.5-flash":{"priority":3,"burst":{"input":2,"output":4}}}`)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-2.5-flash", ServiceTierRates: rates,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, ParamOverride: map[string]any{"service_tier": "priority"}},
		PriceData:   types.PriceData{ModelRatio: 0.5, CompletionRatio: 3, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
	usage := &dto.Usage{PromptTokens: 1000, PromptTokensDetails: dto.InputTokenDetails{AudioTokens: 1000}}
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"priority"}`))
	priority := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, 1500, priority.Quota)
	require.Equal(t, 3.0, priority.AudioInputPrice)
	info.RecordOpenAIServiceTier("default")
	require.Equal(t, priority.Quota, CalculateTextQuota(ctx, info, usage))
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"default"}`))
	standard := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, 500, standard.Quota)
	require.Equal(t, 1.0, standard.AudioInputPrice)

	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"burst"}`))
	info.PriceData.GroupRatioInfo.GroupRatio = 0.5
	usage.PromptTokens += 100
	usage.CompletionTokens = 10
	mixed := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, (500*2+50*2+15*4)/2, mixed.Quota)
	require.Equal(t, 2.0, mixed.AudioInputPrice)
	require.Equal(t, int64(500), mixed.AudioInputQuota.IntPart())

	info.PriceData.UsePrice = true
	info.PriceData.ModelPrice = 0.01
	perCall := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, 2500, perCall.Quota)
	require.Zero(t, perCall.AudioInputPrice)
	info.PriceData.UsePrice = false
	info.TieredBillingSnapshot = makeSnapshot(`tier("base", p + ai * 3)`, 0.5, 1000, 0)
	require.Zero(t, calculateTextQuotaSummary(ctx, info, usage).AudioInputPrice)
	_, quota, result := TryTieredTextSettle(info, usage)
	require.NotNil(t, result)
	require.Equal(t, 1550, quota)
	require.Equal(t, 2.0, result.Parts[0].Terms[1].Ratio)
}

func TestDynamicServiceTierAdjustsBeforeFeesAndRounding(t *testing.T) {
	rates, err := ratio_setting.ParseServiceTierRates(`{"target":{"priority":{"input":2,"output":3,"cache_read":0.5}}}`)
	require.NoError(t, err)
	info := makeRelayInfo(`tier("base", p * 2 + c * 4 + cr + 1)`, 0.5, 100, 0)
	info.ServiceTierRates = rates
	info.OriginModelName = "alias"
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenRouter, UpstreamModelName: "target"}
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"priority"}`))
	info.UpstreamModelName = "response-snapshot"
	usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 1, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 2}}
	_, quota, result := TryTieredTextSettle(info, usage)
	require.NotNil(t, result)
	require.Equal(t, 23.0, result.ActualQuotaBeforeGroup)
	require.Equal(t, 12, quota)
	fees := decimal.NewFromFloat(1.75)
	require.Equal(t, 13, composeTieredTextQuota(info, textQuotaSummary{ToolCallSurchargeQuota: fees}, quota, result))
	other := map[string]any{}
	injectTieredBillingInfo(other, info, result, fees)
	require.Equal(t, ratio_setting.ServiceTierRate{Input: 2, Output: 3, CacheRead: 0.5, CacheWrite: 2}, other["service_tier_ratios"])
	calc := other["billing_calculation"].(billingCalculation)
	require.Equal(t, 13.25, calc.UnroundedQuota)
	require.Equal(t, 1.75, calc.FeesQuota)
	require.Equal(t, 0.000001, calc.Parts[0].FixedUSD)
	info.CaptureUpstreamPricingTier([]byte(`{}`))
	_, quota, result = TryTieredTextSettle(info, usage)
	require.Nil(t, result.AppliedRates)
	require.Equal(t, 6, quota)
}

func TestServiceTierOpenRouterClaudeExpressionInputs(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens: 100, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 50, CachedCreationTokens: 30},
		ClaudeCacheCreation5mTokens: 5, ClaudeCacheCreation1hTokens: 10,
	}
	info := &relaycommon.RelayInfo{
		FinalRequestRelayFormat: types.RelayFormatClaude,
		ChannelMeta:             &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenRouter},
	}
	for _, tc := range []struct {
		expr  string
		quota int
	}{
		{`len == 100 ? tier("base", p * 2) : tier("wrong_length", p)`, 100},
		{`len == 100 ? tier("base", p * 2 + cr + cc * 3 + cc1h * 4) : tier("wrong_length", p)`, 95},
		{`tier("base", p * 2 + cc1h * 4)`, 110},
	} {
		info.TieredBillingSnapshot = makeSnapshot(tc.expr, 1, 100, 0)
		ok, quota, result := TryTieredTextSettle(info, usage)
		require.True(t, ok)
		require.NotNil(t, result)
		require.Equal(t, "base", result.MatchedTier)
		require.Equal(t, tc.quota, quota, tc.expr)
	}
	require.Equal(t, 100, usage.PromptTokens)
	info.ChannelType = constant.ChannelTypeAnthropic
	info.TieredBillingSnapshot = makeSnapshot(`len == 180 ? tier("native", p * 2 + cr) : tier("wrong_length", p)`, 1, 100, 0)
	_, quota, result := TryTieredTextSettle(info, usage)
	require.NotNil(t, result)
	require.Equal(t, "native", result.MatchedTier)
	require.Equal(t, 125, quota)
}

func TestServiceTierClaudeCacheOnly(t *testing.T) {
	rates, err := ratio_setting.ParseServiceTierRates(`{"*":{"priority":{"input":2,"cache_read":3,"cache_write":4}}}`)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-opus-5-5", ServiceTierRates: rates,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic, UpstreamServiceTier: "priority"},
		PriceData:   types.PriceData{ModelRatio: 1, CacheRatio: 0.5, CacheCreationRatio: 1.25, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
	usage := &dto.Usage{UsageSemantic: "anthropic", PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 10, CachedCreationTokens: 4}}
	require.Equal(t, 35, CalculateTextQuota(newLogInfoContext(nil), info, usage))
}

func TestServiceTierHTTPLogUsesForwardedTier(t *testing.T) {
	ctx := newLogInfoContext(nil)
	priority := " Priority "
	for _, req := range []dto.Request{
		&dto.GeneralOpenAIRequest{ServiceTier: []byte(`" Priority "`)},
		&dto.OpenAIResponsesRequest{ServiceTier: priority},
		&dto.OpenAIResponsesCompactionRequest{ServiceTier: &priority},
		&dto.ClaudeRequest{ServiceTier: priority},
	} {
		info := &relaycommon.RelayInfo{Request: req, RelayMode: relayconstant.RelayModeResponses, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenRouter}}
		info.CaptureUpstreamPricingTier([]byte(`{}`))
		log := func() map[string]any { return GenerateTextOtherInfo(ctx, info, 1, 1, 1, 0, 0, 0, -1) }
		require.Equal(t, "priority", log()["requested_service_tier"], "%T", req)
		require.NotContains(t, log(), "service_tier")
		info.RecordOpenAIServiceTier("default")
		require.NotContains(t, log(), "service_tier")
		info.ParamOverride = map[string]any{"service_tier": "default"}
		info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"default"}`))
		info.RecordOpenAIServiceTier("priority")
		other := log()
		require.Equal(t, "priority", other["requested_service_tier"])
		require.Equal(t, "default", other["service_tier"])
		require.NotContains(t, other, "service_tier_ratio")
		require.NotContains(t, other, "responses_ws")
	}
}

func TestServiceTierRatesFrozenAndLoggedSeparately(t *testing.T) {
	saved := ratio_setting.ServiceTierRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"claude-opus-5":{"economy":0.4}}`))
	ctx := newLogInfoContext(nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-opus-5",
		Request:         &dto.ClaudeRequest{ServiceTier: "economy", Speed: []byte(`"fast"`)},
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true, AllowSpeed: true}},
		PriceData:       types.PriceData{ModelRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
	require.Equal(t, 0.8, info.PricingPreview(ctx).EffectiveModelRatio())
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{}`))
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"economy","speed":"fast"}`))
	summary := calculateTextQuotaSummary(ctx, info, &dto.Usage{PromptTokens: 100})
	require.Equal(t, 80, summary.Quota)
	other := GenerateTextOtherInfo(ctx, info, summary.ModelRatio, 1, 1, 0, 0, 0, -1)
	require.Equal(t, 2.0, other["speed_ratio"])
	require.Equal(t, 0.4, other["service_tier_ratio"])
	info.RecordOpenAIServiceTier("standard")
	require.Equal(t, 0.8, info.EffectiveModelRatio())
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"standard","speed":"fast"}`))
	require.Equal(t, 2.0, info.EffectiveModelRatio())
	info.CaptureUpstreamPricingTier([]byte(`{}`))
	require.Equal(t, 1.0, info.EffectiveModelRatio())
}

func TestServiceTierSplitChargesAndLogs(t *testing.T) {
	ctx := newLogInfoContext(nil)
	rates, err := ratio_setting.ParseServiceTierRates(`{"*":{"burst":{"input":3,"output":4,"cache_read":2,"cache_write":5}}}`)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{OriginModelName: "claude-opus-5", ServiceTierRates: rates,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic, UpstreamServiceTier: "burst", UpstreamSpeed: "fast"},
		PriceData:   types.PriceData{ModelRatio: 2, CompletionRatio: 5, CacheRatio: 0.1, CacheCreationRatio: 1.25, CacheCreation5mRatio: 1.25, CacheCreation1hRatio: 2, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.5}}}
	usage := &dto.Usage{UsageSemantic: "anthropic", PromptTokens: 100, CompletionTokens: 10, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 200, CachedCreationTokens: 16}, ClaudeCacheCreation5mTokens: 8, ClaudeCacheCreation1hTokens: 4}
	s := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, (100*3+50*4+20*2+(5+10+8)*5)*2, s.Quota)
	require.Equal(t, float64(s.Quota), s.Calculation.UnroundedQuota)
	part := s.Calculation.Parts[0]
	require.Equal(t, 2.0, part.Multiplier)
	require.Equal(t, []billingexpr.BillingTerm{
		{Key: "p", Tokens: 100, Price: 4, Ratio: 3},
		{Key: "c", Tokens: 10, Price: 20, Ratio: 4},
		{Key: "cr", Tokens: 200, Price: 0.4, Ratio: 2},
		{Key: "cc", Tokens: 4, Price: 5, Ratio: 5},
		{Key: "cc5m", Tokens: 8, Price: 5, Ratio: 5},
		{Key: "cc1h", Tokens: 4, Price: 8, Ratio: 5},
	}, part.Terms)
	require.Equal(t, 12.0, s.ModelRatio)
	require.InDelta(t, 20.0/3, s.CompletionRatio, 1e-12)
	require.InDelta(t, 0.2/3, s.CacheRatio, 1e-12)
	require.InDelta(t, 10.0/3, s.CacheCreationRatio1h, 1e-12)
	require.Equal(t, 5.0, info.PriceData.CompletionRatio)
	log := func() map[string]any {
		return GenerateTextOtherInfo(ctx, info, s.ModelRatio, s.GroupRatio, s.CompletionRatio, s.CacheTokens, s.CacheRatio, 0, -1)
	}
	other := log()
	require.Equal(t, 2.0, other["speed_ratio"])
	require.NotContains(t, other, "service_tier_ratio")
	require.Equal(t, ratio_setting.ServiceTierRate{Input: 3, Output: 4, CacheRead: 2, CacheWrite: 5}, other["service_tier_ratios"])
	info.PriceData.UsePrice = true
	require.NotContains(t, log(), "service_tier_ratios")
	info.PriceData.UsePrice = false
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{}
	require.NotContains(t, log(), "service_tier_ratios")
}

func TestOpenAIServiceTierRoundsAfterScaling(t *testing.T) {
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-6.2-sol",
		StartTime:       time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamServiceTier: "ultrafast"},
		PriceData:       types.PriceData{ModelRatio: 0.7, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
	summary := calculateTextQuotaSummary(newLogInfoContext(nil), info, &dto.Usage{PromptTokens: 5})
	require.Equal(t, 11, summary.Quota)
}

func TestOpenAIServiceTierChargesTokensButNotToolCalls(t *testing.T) {
	ctx := newLogInfoContext(nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: "alias",
		RelayMode:       relayconstant.RelayModeResponses,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "gpt-6-astra",
			ParamOverride:     map[string]any{"service_tier": "ultrafast"},
		},
		PriceData: types.PriceData{
			ModelRatio:      1,
			CompletionRatio: 5,
			CacheRatio:      0.1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 0.5},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{dto.BuildInToolFileSearch: {CallCount: 1}},
		},
	}
	usage := &dto.Usage{PromptTokens: 1000, CompletionTokens: 100, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 200}}
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"ultrafast"}`))
	info.RecordOpenAIServiceTier("")
	summary := calculateTextQuotaSummary(ctx, info, usage)
	require.Equal(t, 660*6+625, summary.Quota)
	require.Equal(t, 625.0, summary.Calculation.FeesQuota)
	require.Equal(t, 800.0, summary.Calculation.Parts[0].Terms[0].Tokens)
	require.Equal(t, 1.0, info.PriceData.ModelRatio)
	other := GenerateTextOtherInfo(ctx, info, summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio, summary.CacheTokens, summary.CacheRatio, summary.ModelPrice, -1)
	require.Equal(t, "ultrafast", other["service_tier"])
	require.Equal(t, 6.0, other["service_tier_ratio"])
	require.Equal(t, 6.0, other["model_ratio"])

	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"fast"}`))
	info.RecordOpenAIServiceTier("default")
	require.Equal(t, 660*2+625, calculateTextQuotaSummary(ctx, info, usage).Quota)
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"default"}`))
	require.Equal(t, 660+625, calculateTextQuotaSummary(ctx, info, usage).Quota)
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"fast"}`))
	info.PriceData.UsePrice = true
	info.PriceData.ModelPrice = 0.01
	require.Equal(t, 2500+625, calculateTextQuotaSummary(ctx, info, usage).Quota)
	info.PriceData.UsePrice = false
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{}
	require.Equal(t, 1.0, info.TokenPriceMultiplier())
}

func TestClaudeSpeedChargesTokensAndCacheButNotWebSearch(t *testing.T) {
	ctx := newLogInfoContext(nil)
	ctx.Set("claude_web_search_requests", 1)
	info := &relaycommon.RelayInfo{
		OriginModelName: "alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeAnthropic,
			UpstreamModelName: "claude-opus-5-5",
			ParamOverride:     map[string]any{"speed": "fast"},
		},
		PriceData: types.PriceData{
			ModelRatio:           2,
			CompletionRatio:      5,
			CacheRatio:           0.05,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 0.5},
		},
	}
	usage := &dto.Usage{
		UsageSemantic:               "anthropic",
		PromptTokens:                100,
		CompletionTokens:            10,
		PromptTokensDetails:         dto.InputTokenDetails{CachedTokens: 200, CachedCreationTokens: 12},
		ClaudeCacheCreation5mTokens: 8,
		ClaudeCacheCreation1hTokens: 4,
	}
	info.CaptureUpstreamPricingTier([]byte(`{"speed":"fast","service_tier":"auto"}`))
	summary := calculateTextQuotaSummary(ctx, info, usage)
	const tokens = 100 + 50 + 10 + 10 + 8
	require.Equal(t, tokens*2+2500, summary.Quota)
	require.Equal(t, 2.0, info.PriceData.ModelRatio)
	other := GenerateTextOtherInfo(ctx, info, summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio, summary.CacheTokens, summary.CacheRatio, summary.ModelPrice, -1)
	require.Equal(t, "fast", other["speed"])
	require.Equal(t, 2.0, other["speed_ratio"])
	require.Equal(t, 4.0, other["model_ratio"])
	require.Equal(t, "auto", other["service_tier"])
	require.NotContains(t, other, "service_tier_ratio")

	info.CaptureUpstreamPricingTier([]byte(`{"speed":"standard"}`))
	require.Equal(t, tokens+2500, calculateTextQuotaSummary(ctx, info, usage).Quota)
	info.CaptureUpstreamPricingTier([]byte(`{"speed":"fast"}`))
	info.PriceData.UsePrice = true
	require.Equal(t, 1.0, info.TokenPriceMultiplier())
	info.PriceData.UsePrice = false
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{}
	require.Equal(t, 1.0, info.TokenPriceMultiplier())
	other = GenerateTextOtherInfo(ctx, info, 2, 0.5, 5, 200, 0.05, 0, -1)
	require.Equal(t, "fast", other["speed"])
	require.NotContains(t, other, "speed_ratio")
}

func TestCalculateTextQuotaSummaryUnifiedForClaudeSemantic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 200,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         100,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
	}

	priceData := types.PriceData{
		ModelRatio:           1,
		CompletionRatio:      2,
		CacheRatio:           0.1,
		CacheCreationRatio:   1.25,
		CacheCreation5mRatio: 1.25,
		CacheCreation1hRatio: 2,
		GroupRatioInfo: types.GroupRatioInfo{
			GroupRatio: 1,
		},
	}

	chatRelayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatOpenAI,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData:               priceData,
		StartTime:               time.Now(),
	}
	messageRelayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatClaude,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData:               priceData,
		StartTime:               time.Now(),
	}

	chatSummary := calculateTextQuotaSummary(ctx, chatRelayInfo, usage)
	messageSummary := calculateTextQuotaSummary(ctx, messageRelayInfo, usage)

	require.Equal(t, messageSummary.Quota, chatSummary.Quota)
	require.Equal(t, messageSummary.CacheCreationTokens5m, chatSummary.CacheCreationTokens5m)
	require.Equal(t, messageSummary.CacheCreationTokens1h, chatSummary.CacheCreationTokens1h)
	require.True(t, chatSummary.IsClaudeUsageSemantic)
	require.Equal(t, 1488, chatSummary.Quota)
}

func TestCalculateTextQuotaSummaryUsesSplitClaudeCacheCreationRatios(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:             types.RelayFormatOpenAI,
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "claude-3-7-sonnet",
		PriceData: types.PriceData{
			ModelRatio:           1,
			CompletionRatio:      1,
			CacheRatio:           0,
			CacheCreationRatio:   1,
			CacheCreation5mRatio: 2,
			CacheCreation1hRatio: 3,
			GroupRatioInfo: types.GroupRatioInfo{
				GroupRatio: 1,
			},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 0,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 10,
		},
		ClaudeCacheCreation5mTokens: 2,
		ClaudeCacheCreation1hTokens: 3,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// 100 + remaining(5)*1 + 2*2 + 3*3 = 118
	require.Equal(t, 118, summary.Quota)
}

func TestCalculateTextQuotaSummaryUsesAnthropicUsageSemanticFromUpstreamUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "claude-3-7-sonnet",
		PriceData: types.PriceData{
			ModelRatio:           1,
			CompletionRatio:      2,
			CacheRatio:           0.1,
			CacheCreationRatio:   1.25,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo: types.GroupRatioInfo{
				GroupRatio: 1,
			},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 200,
		UsageSemantic:    "anthropic",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         100,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	require.True(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, "anthropic", summary.UsageSemantic)
	require.Equal(t, 1488, summary.Quota)
}

func TestCacheWriteTokensTotal(t *testing.T) {
	t.Run("split cache creation", func(t *testing.T) {
		summary := textQuotaSummary{
			CacheCreationTokens:   50,
			CacheCreationTokens5m: 10,
			CacheCreationTokens1h: 20,
		}
		require.Equal(t, 50, cacheWriteTokensTotal(summary))
	})

	t.Run("legacy cache creation", func(t *testing.T) {
		summary := textQuotaSummary{CacheCreationTokens: 50}
		require.Equal(t, 50, cacheWriteTokensTotal(summary))
	})

	t.Run("split cache creation without aggregate remainder", func(t *testing.T) {
		summary := textQuotaSummary{
			CacheCreationTokens5m: 10,
			CacheCreationTokens1h: 20,
		}
		require.Equal(t, 30, cacheWriteTokensTotal(summary))
	})
}

func TestCalculateTextQuotaSummaryHandlesLegacyClaudeDerivedOpenAIUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "claude-3-7-sonnet",
		PriceData: types.PriceData{
			ModelRatio:           1,
			CompletionRatio:      5,
			CacheRatio:           0.1,
			CacheCreationRatio:   1.25,
			CacheCreation5mRatio: 1.25,
			CacheCreation1hRatio: 2,
			GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     62,
		CompletionTokens: 95,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 3544,
		},
		ClaudeCacheCreation5mTokens: 586,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// 62 + 3544*0.1 + 586*1.25 + 95*5 = 1624.9 => 1624
	require.Equal(t, 1624, summary.Quota)
}

func TestCalculateTextQuotaSummarySeparatesOpenRouterCacheReadFromPromptBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "openai/gpt-4.1",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: types.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     types.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 2432,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// OpenRouter OpenAI-format display keeps prompt_tokens as total input,
	// but billing still separates normal input from cache read tokens.
	// quota = (2604 - 2432) + 2432*0.1 + 383 = 798.2 => 798
	require.Equal(t, 2604, summary.PromptTokens)
	require.Equal(t, 798, summary.Quota)
}

func TestCalculateTextQuotaSummarySeparatesOpenRouterCacheCreationFromPromptBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "openai/gpt-4.1",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: types.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     types.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// prompt_tokens is still logged as total input, but cache creation is billed separately.
	// quota = (2604 - 100) + 100*1.25 + 383 = 3012
	require.Equal(t, 2604, summary.PromptTokens)
	require.Equal(t, 3012, summary.Quota)
}

func TestCalculateTextQuotaSummaryKeepsPrePRClaudeOpenRouterBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		FinalRequestRelayFormat: types.RelayFormatClaude,
		OriginModelName:         "anthropic/claude-3.7-sonnet",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenRouter,
		},
		PriceData: types.PriceData{
			ModelRatio:         1,
			CompletionRatio:    1,
			CacheRatio:         0.1,
			CacheCreationRatio: 1.25,
			GroupRatioInfo:     types.GroupRatioInfo{GroupRatio: 1},
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     2604,
		CompletionTokens: 383,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 2432,
		},
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// Pre-PR PostClaudeConsumeQuota behavior for OpenRouter:
	// prompt = 2604 - 2432 = 172
	// quota = 172 + 2432*0.1 + 383 = 798.2 => 798
	require.True(t, summary.IsClaudeUsageSemantic)
	require.Equal(t, 172, summary.PromptTokens)
	require.Equal(t, 798, summary.Quota)
}

func TestComposeTieredTextQuotaKeepsToolCallSurcharges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "o1",
		ImageGenerationUsage: relaycommon.ImageGenerationUsage{
			ToolCalls: []relaycommon.ImageGenerationCallInfo{{Quality: "low", Size: "1024x1024"}},
		},
		PriceData: types.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: &relaycommon.BuildInToolInfo{
					CallCount: 1,
				},
				dto.BuildInToolFileSearch: &relaycommon.BuildInToolInfo{
					CallCount: 2,
				},
			},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)
	quota := composeTieredTextQuota(relayInfo, summary, 1000, &billingexpr.TieredResult{
		ActualQuotaBeforeGroup: 1000,
		ActualQuotaAfterGroup:  1000,
	})

	require.Equal(t, int64(13000), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 14000, quota)
}

func newImageGenerationBillingInfo(groupRatio float64, imageUsage relaycommon.ImageGenerationUsage) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName:      "gpt-5.2",
		ImageGenerationUsage: imageUsage,
		PriceData: types.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: groupRatio},
		},
		StartTime: time.Now(),
	}
}

func TestImageGenerationSurchargeBillsEveryCallPreviewAndSvgAuthoring(t *testing.T) {
	withPricingEnvironment(t)
	withRatioSettings(t, `{"svg-author-test":2}`, `{"svg-author-test":4}`, `{}`, `{}`)
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := newImageGenerationBillingInfo(1.5, relaycommon.ImageGenerationUsage{
		ToolCalls: []relaycommon.ImageGenerationCallInfo{
			{Quality: "low", Size: "1024x1024"},
			{Quality: "high", Size: "1024x1536"},
		},
		PartialImages: 2,
		SvgUsages: []dto.ImageSvgUsage{
			{Model: "svg-author-test", InputTokens: 10, OutputTokens: 30, TotalTokens: 40},
		},
	})

	summary := calculateTextQuotaSummary(ctx, relayInfo, &dto.Usage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150})

	require.Equal(t, 2, summary.ImageGenerationCallCount)
	require.Equal(t, 2, summary.ImageGenerationPartialImages)
	require.InDelta(t, 0.269, summary.ImageGenerationCallPrice, 1e-9)
	// svg: (10 + 30*4) tokens * model ratio 2 * group ratio 1.5
	require.Equal(t, int64(390), summary.SvgAuthoringQuota.IntPart())
	// images: $0.269 * 500000 * group ratio 1.5, plus the svg part
	require.Equal(t, int64(202140), summary.ToolCallSurchargeQuota.Round(0).IntPart())
}

func TestImageGenerationSurchargeSkipsSvgAuthoringWithoutModelRatio(t *testing.T) {
	withPricingEnvironment(t)
	withRatioSettings(t, `{}`, `{}`, `{}`, `{}`)
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := newImageGenerationBillingInfo(1, relaycommon.ImageGenerationUsage{
		ToolCalls: []relaycommon.ImageGenerationCallInfo{{Quality: "low", Size: "1024x1024"}},
		SvgUsages: []dto.ImageSvgUsage{{Model: "svg-unknown-model", InputTokens: 10, OutputTokens: 30, TotalTokens: 40}},
	})

	summary := calculateTextQuotaSummary(ctx, relayInfo, &dto.Usage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150})

	require.True(t, summary.SvgAuthoringQuota.IsZero())
	require.Equal(t, int64(5500), summary.ToolCallSurchargeQuota.Round(0).IntPart())
}

func TestImageGenerationSurchargeIsZeroWithoutImageUsage(t *testing.T) {
	withPricingEnvironment(t)
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	summary := calculateTextQuotaSummary(ctx, newImageGenerationBillingInfo(1, relaycommon.ImageGenerationUsage{}), &dto.Usage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150})

	require.Zero(t, summary.ImageGenerationCallPrice)
	require.True(t, summary.ToolCallSurchargeQuota.IsZero())
}

func TestComposeTieredTextQuotaFallbackKeepsToolCallSurcharges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Set("claude_web_search_requests", 2)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet",
		PriceData: types.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1.25},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1.25,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)
	quota := composeTieredTextQuota(relayInfo, summary, 1250, nil)

	require.Equal(t, int64(12500), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 13750, quota)
}

func TestComposeTieredTextQuotaErrorFallbackUsesPreConsumedQuota(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Set("claude_web_search_requests", 2)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "claude-3-7-sonnet",
		PriceData: types.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1.25},
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			GroupRatio:                1.25,
			EstimatedQuotaBeforeGroup: 1000,
		},
		StartTime: time.Now(),
	}

	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	// tieredResult=nil simulates a settlement error where TryTieredSettle
	// falls back to FinalPreConsumedQuota (2000), which differs from
	// EstimatedQuotaBeforeGroup * GroupRatio (1250).
	preConsumedFallback := 2000
	quota := composeTieredTextQuota(relayInfo, summary, preConsumedFallback, nil)

	require.Equal(t, int64(12500), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 14500, quota)
}
