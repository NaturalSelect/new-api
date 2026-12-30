package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelPriceHelperOpenAIServiceTier(t *testing.T) {
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-6-astra":0.5}`))

	chat := &dto.GeneralOpenAIRequest{ServiceTier: []byte(`"fast"`)}
	responses := &dto.OpenAIResponsesRequest{ServiceTier: "ultrafast"}
	for _, tc := range []struct {
		name        string
		request     dto.Request
		channel     int
		allowed     bool
		passThrough bool
		ratio       int
	}{
		{"no tier", &dto.GeneralOpenAIRequest{}, constant.ChannelTypeOpenAI, true, false, 1},
		{"chat", chat, constant.ChannelTypeOpenAI, true, false, 2},
		{"responses", responses, constant.ChannelTypeOpenAI, true, false, 6},
		{"filtered", responses, constant.ChannelTypeOpenAI, false, false, 1},
		{"passthrough", responses, constant.ChannelTypeCodex, false, true, 6},
		{"other provider", chat, constant.ChannelTypeAnthropic, true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(ctx, constant.ContextKeyChannelType, tc.channel)
			common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: tc.allowed})
			common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passThrough})
			info := &relaycommon.RelayInfo{OriginModelName: "gpt-6-astra", UsingGroup: "default", Request: tc.request, RelayMode: relayconstant.RelayModeResponses}
			if _, chat := tc.request.(*dto.GeneralOpenAIRequest); chat {
				info.RelayMode = relayconstant.RelayModeChatCompletions
			}
			prompt := max(common.PreConsumedQuota, 1000)
			price, err := ModelPriceHelper(ctx, info, prompt, &types.TokenCountMeta{MaxTokens: 100})
			require.NoError(t, err)
			require.Nil(t, info.ChannelMeta)
			require.Equal(t, (prompt+100)*tc.ratio/2, price.QuotaToPreConsume)
			require.Equal(t, 0.5, price.ModelRatio)
			if tc.passThrough {
				info.InitChannelMeta(ctx)
				info.RecordOpenAIServiceTier("default")
				require.Equal(t, 6.0, info.TokenPriceMultiplier())
				common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
				info.InitChannelMeta(ctx)
				info.CaptureUpstreamPricingTier([]byte(`{}`))
				info.RecordOpenAIServiceTier("priority")
				require.Empty(t, info.UpstreamServiceTier)
				require.Equal(t, 1.0, info.TokenPriceMultiplier())
			}
		})
	}
}

func TestServiceTierSplitPreconsume(t *testing.T) {
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"split":0.5}`))
	rates, err := ratio_setting.ParseServiceTierRates(`{"split":{"burst":{"input":2,"output":5}}}`)
	require.NoError(t, err)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: true})
	info := &relaycommon.RelayInfo{OriginModelName: "split", UsingGroup: "default", Request: &dto.OpenAIResponsesRequest{ServiceTier: "burst"}, ServiceTierRates: rates}
	price, err := ModelPriceHelper(ctx, info, 10, &types.TokenCountMeta{MaxTokens: 100})
	require.NoError(t, err)
	require.Equal(t, max(10, common.PreConsumedQuota)+250, price.QuotaToPreConsume)
	require.Equal(t, 0.5, info.PriceData.ModelRatio)
}

func TestServiceTierLocalModelPrecharge(t *testing.T) {
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"local":1}`))
	rates, err := ratio_setting.ParseServiceTierRates(`{"local":{"priority":0.29}}`)
	require.NoError(t, err)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("model_mapping", `{"local":"gpt-6.3-astra"}`)
	common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: true})
	info := &relaycommon.RelayInfo{OriginModelName: "local", UsingGroup: "default", Request: &dto.OpenAIResponsesRequest{ServiceTier: "priority"}, ServiceTierRates: rates}
	price, err := ModelPriceHelper(ctx, info, 10000, &types.TokenCountMeta{MaxTokens: 100})
	require.NoError(t, err)
	require.Equal(t, 2929, price.QuotaToPreConsume)
}

func TestServiceTierPassthroughModelSelection(t *testing.T) {
	rates, err := ratio_setting.ParseServiceTierRates(`{"target":{"priority":4}}`)
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		channel int
		req     dto.Request
		mapped  bool
		ratio   float64
	}{
		{"Responses", constant.ChannelTypeOpenAI, &dto.OpenAIResponsesRequest{ServiceTier: "priority"}, false, 1},
		{"Claude speed", constant.ChannelTypeAnthropic, &dto.ClaudeRequest{Speed: []byte(`"fast"`)}, false, 2},
		{"Azure deployment", constant.ChannelTypeAzure, &dto.GeneralOpenAIRequest{ServiceTier: []byte(`"priority"`)}, true, 4},
		{"Azure Responses", constant.ChannelTypeAzure, &dto.OpenAIResponsesRequest{ServiceTier: "priority"}, false, 1},
		{"Vertex deployment", constant.ChannelTypeVertexAi, &dto.ClaudeRequest{ServiceTier: "priority"}, true, 4},
		{"Baidu URL", constant.ChannelTypeBaidu, &dto.GeneralOpenAIRequest{ServiceTier: []byte(`"priority"`)}, true, 4},
		{"Custom URL", constant.ChannelTypeCustom, &dto.OpenAIResponsesRequest{ServiceTier: "priority"}, true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			c.Set("model_mapping", `{"claude-opus-5-5":"target"}`)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "/models/{model}")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-opus-5-5")
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channel)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})
			info := &relaycommon.RelayInfo{OriginModelName: "claude-opus-5-5", Request: tc.req, ServiceTierRates: rates}
			preview := pricingPreview(c, info)
			require.Equal(t, tc.ratio, preview.TokenPriceMultiplier())
			require.Nil(t, info.ChannelMeta)
			info.InitChannelMeta(c)
			require.NoError(t, ModelMappedHelper(c, info, nil))
			require.Equal(t, tc.mapped, info.IsModelMapped)
			_, err := info.PassthroughBody(c)
			require.NoError(t, err)
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			info.UpstreamModelName = "response-snapshot"
			require.Equal(t, tc.ratio, info.TokenPriceMultiplier())
		})
	}
}

func TestServiceTierGlobalPassthroughCompact(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	old := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = old })
	settings.PassThroughRequestEnabled = true
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
	c.Set("model_mapping", `{"gpt-4o":"gpt-5.5"}`)
	local := ratio_setting.WithCompactModelSuffix("gpt-4o")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, local)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	req := &dto.OpenAIResponsesCompactionRequest{Model: "gpt-4o", ServiceTier: common.GetPointer("priority")}
	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponsesCompact, OriginModelName: local, Request: req}
	preview := pricingPreview(c, info)
	require.Equal(t, 1.7, preview.ServiceTierRatio())
	require.Equal(t, "gpt-4o", req.Model)
	info.InitChannelMeta(c)
	require.NoError(t, ModelMappedHelper(c, info, nil))
	require.Equal(t, local, info.OriginModelName)
	require.Equal(t, "gpt-4o", info.UpstreamModelName)
	require.False(t, info.IsModelMapped)

	info.IsChannelTest = true
	info.InitChannelMeta(c)
	require.NoError(t, ModelMappedHelper(c, info, req))
	require.Equal(t, "gpt-5.5", req.Model)
	require.True(t, info.IsModelMapped)
	require.Equal(t, 2.5, info.ServiceTierRatio())
}

func TestServiceTierNestedPreview(t *testing.T) {
	for _, channel := range []int{constant.ChannelTypePoeOpenAI, constant.ChannelTypeOpenAI} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelType, channel)
		common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: true})
		info := &relaycommon.RelayInfo{OriginModelName: "test", Request: &dto.GeneralOpenAIRequest{ExtraBody: []byte(`{"service_tier":"premium"}`)}}
		require.Equal(t, channel == constant.ChannelTypePoeOpenAI, info.NeedsPricingPreview(c))
		preview := pricingPreview(c, info)
		require.Equal(t, channel == constant.ChannelTypePoeOpenAI, preview.UpstreamServiceTier == "premium")
	}
}

func TestServiceTierGeminiOverride(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"service_tier": "premium"})
	info := &relaycommon.RelayInfo{OriginModelName: "test", Request: &dto.GeminiChatRequest{}}
	preview := pricingPreview(c, info)
	require.Equal(t, "premium", preview.UpstreamServiceTier)
}

func TestServiceTierPricingPreview(t *testing.T) {
	saved := ratio_setting.ServiceTierRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"target":{"economy":0.5,"priority":3}}`))
	for _, tc := range []struct {
		name     string
		allow    bool
		override map[string]any
		want     string
		ratio    float64
	}{
		{"filtered", false, nil, "", 1},
		{"mapped", true, nil, "economy", 0.5},
		{"injected", false, map[string]any{"service_tier": "priority"}, "priority", 3},
		{"replaced", true, map[string]any{"service_tier": "priority"}, "priority", 3},
		{"removed", true, map[string]any{"operations": []any{map[string]any{"mode": "delete", "path": "service_tier"}}}, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set("model_mapping", `{"alias":"target"}`)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAzure)
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: tc.allow})
			common.SetContextKey(c, constant.ContextKeyChannelParamOverride, tc.override)
			req := &dto.OpenAIResponsesRequest{Model: "alias", ServiceTier: "economy"}
			info := &relaycommon.RelayInfo{OriginModelName: "alias", Request: req}
			preview := pricingPreview(c, info)
			require.Equal(t, tc.want, *preview.BillingServiceTier())
			require.Equal(t, tc.ratio, preview.TokenPriceMultiplier())
			require.Nil(t, info.ChannelMeta)
			require.Empty(t, info.ParamOverrideAudit)
			require.Equal(t, "alias", req.Model)
			require.Equal(t, "economy", req.ServiceTier)
		})
	}
}

func TestModelPriceHelperClaudeSpeed(t *testing.T) {
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"claude-opus-5-5":2}`))
	for _, tc := range []struct {
		name        string
		channel     int
		allowed     bool
		passThrough bool
		multiplier  int
	}{
		{"allowed", constant.ChannelTypeAnthropic, true, false, 2},
		{"filtered", constant.ChannelTypeAnthropic, false, false, 1},
		{"passthrough", constant.ChannelTypePoeAnthropic, false, true, 2},
		{"other provider", constant.ChannelTypeOpenAI, true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(ctx, constant.ContextKeyChannelType, tc.channel)
			common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowSpeed: tc.allowed})
			common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passThrough})
			info := &relaycommon.RelayInfo{
				OriginModelName: "claude-opus-5-5",
				UsingGroup:      "default",
				Request:         &dto.ClaudeRequest{Speed: []byte(`"fast"`)},
			}
			prompt := max(common.PreConsumedQuota, 1000)
			price, err := ModelPriceHelper(ctx, info, prompt, &types.TokenCountMeta{MaxTokens: 100})
			require.NoError(t, err)
			require.Equal(t, (prompt+100)*2*tc.multiplier, price.QuotaToPreConsume)
			require.Equal(t, 2.0, price.ModelRatio)
			info.InitChannelMeta(ctx)
			if !tc.passThrough {
				body, err := relaycommon.RemoveDisabledFields([]byte(`{"speed":"fast"}`), info.ChannelOtherSettings, false)
				require.NoError(t, err)
				info.CaptureUpstreamPricingTier(body)
			}
			require.Equal(t, float64(tc.multiplier), info.TokenPriceMultiplier())
			common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
			info.InitChannelMeta(ctx)
			require.Empty(t, info.UpstreamSpeed)
			require.Equal(t, 1.0, info.TokenPriceMultiplier())
		})
	}
}

func TestDynamicServiceTierPreview(t *testing.T) {
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"alias":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"alias":"len <= 100 ? tier(\"base\", p * 2 + c * 3 + 10) : tier(\"long\", p * 5)"}`,
	}))
	rates, err := ratio_setting.ParseServiceTierRates(`{"target":{"premium":{"input":2,"output":3},"flex":0.5}}`)
	require.NoError(t, err)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Set("model_mapping", `{"alias":"target"}`)
	info := &relaycommon.RelayInfo{
		OriginModelName: "alias", UsingGroup: "default", ServiceTierRates: rates,
		Request: &dto.OpenAIResponsesRequest{Model: "alias", ServiceTier: "premium"},
	}
	check := func(want int) {
		t.Helper()
		price, err := ModelPriceHelper(ctx, info, 100, &types.TokenCountMeta{MaxTokens: 10})
		require.NoError(t, err)
		require.Equal(t, want, price.QuotaToPreConsume)
		require.Equal(t, "base", info.TieredBillingSnapshot.EstimatedTier)
		require.Equal(t, want, info.TieredBillingSnapshot.EstimatedQuotaAfterGroup)
		require.Nil(t, info.ChannelMeta)
	}
	check(120)
	common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: true})
	check(250)
	common.SetContextKey(ctx, constant.ContextKeyChannelParamOverride, map[string]any{"service_tier": "flex"})
	check(63)
}

func TestServiceTierExpressionPreview(t *testing.T) {
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"tiered-model":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"tiered-model":"param(\"service_tier\") == \"priority\" ? tier(\"priority\", p * 4) : tier(\"regular\", p)"}`,
	}))
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		OriginModelName: "tiered-model", UsingGroup: "default",
		Request:             &dto.OpenAIResponsesRequest{ServiceTier: "priority"},
		BillingRequestInput: &billingexpr.RequestInput{Body: []byte(`{"service_tier":"priority"}`)},
	}
	price, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, 500, price.QuotaToPreConsume)
	common.SetContextKey(ctx, constant.ContextKeyChannelParamOverride, map[string]any{"service_tier": "priority"})
	price, err = ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, 2000, price.QuotaToPreConsume)
}

func TestModelPriceHelperTieredUsesPreloadedRequestInput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"tiered-test-model":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"tiered-test-model":"param(\"stream\") == true ? tier(\"stream\", p * 3) : tier(\"base\", p * 2)"}`,
	}))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodPost, "/api/channel/test/1", nil)
	req.Body = nil
	req.ContentLength = 0
	req.Header.Set("Content-Type", "application/json")
	ctx.Request = req
	ctx.Set("group", "default")

	info := &relaycommon.RelayInfo{
		OriginModelName: "tiered-test-model",
		UserGroup:       "default",
		UsingGroup:      "default",
		RequestHeaders:  map[string]string{"Content-Type": "application/json"},
		BillingRequestInput: &billingexpr.RequestInput{
			Headers: map[string]string{"Content-Type": "application/json"},
			Body:    []byte(`{"stream":true}`),
		},
	}

	priceData, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, 1500, priceData.QuotaToPreConsume)
	require.NotNil(t, info.TieredBillingSnapshot)
	require.Equal(t, "stream", info.TieredBillingSnapshot.EstimatedTier)
	require.Equal(t, billing_setting.BillingModeTieredExpr, info.TieredBillingSnapshot.BillingMode)
	require.Equal(t, common.QuotaPerUnit, info.TieredBillingSnapshot.QuotaPerUnit)
}

func TestModelPriceHelperTieredPreConsumeMaxTokensFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":    `{"tiered-fallback-model":"tiered_expr"}`,
		"billing_setting.billing_expr":    `{"tiered-fallback-model":"tier(\"base\", p * 3 + c * 15)"}`,
		"group_ratio_setting.group_ratio": `{"default":1,"free":0}`,
	}))

	const promptTokens = 1000

	cases := []struct {
		name      string
		group     string
		maxTokens int
		expected  int
	}{
		{
			// max_tokens omitted in a paid group -> fall back to 8192 completion tokens.
			// p*3 + c*15 = 1000*3 + 8192*15 = 125880 -> /1e6 * 500000 = 62940
			name:      "non-free group falls back to 8192 completion tokens",
			group:     "default",
			maxTokens: 0,
			expected:  62940,
		},
		{
			// explicit max_tokens is used verbatim, no fallback.
			// 1000*3 + 100*15 = 4500 -> /1e6 * 500000 = 2250
			name:      "explicit max_tokens is used verbatim",
			group:     "default",
			maxTokens: 100,
			expected:  2250,
		},
		{
			// free group (ratio 0) stays zero; fallback is gated on non-zero group ratio.
			name:      "free group stays zero without fallback",
			group:     "free",
			maxTokens: 0,
			expected:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			req.Header.Set("Content-Type", "application/json")
			ctx.Request = req
			ctx.Set("group", tc.group)

			info := &relaycommon.RelayInfo{
				OriginModelName: "tiered-fallback-model",
				UserGroup:       tc.group,
				UsingGroup:      tc.group,
				RequestHeaders:  map[string]string{"Content-Type": "application/json"},
				BillingRequestInput: &billingexpr.RequestInput{
					Headers: map[string]string{"Content-Type": "application/json"},
					Body:    []byte(`{}`),
				},
			}

			priceData, err := ModelPriceHelper(ctx, info, promptTokens, &types.TokenCountMeta{MaxTokens: tc.maxTokens})
			require.NoError(t, err)
			require.Equal(t, tc.expected, priceData.QuotaToPreConsume)
		})
	}
}
