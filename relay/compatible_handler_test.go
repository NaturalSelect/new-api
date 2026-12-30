package relay

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) {
	// NOTE: Async relay metrics may still read this switch after an individual test returns.
	common.RedisEnabled = false
	m.Run()
}

const tierTestBalance = 10_000_000

type tierTestRequest struct {
	Model       string `json:"model"`
	ServiceTier string `json:"service_tier"`
	Speed       string `json:"speed"`
}

func newTierBillingContext(t *testing.T, channel int, pass bool, path, body, response string) (*gin.Context, <-chan tierTestRequest) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldSQLite := common.UsingSQLite
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.UsingSQLite = oldSQLite
		require.NoError(t, sqlDB.Close())
	})
	model.DB, model.LOG_DB = db, db
	common.UsingSQLite = true
	model.InitCol()
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Token{}, &model.Log{}, &model.TokenStatsCache{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "test", Quota: tierTestBalance, Status: common.UserStatusEnabled}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "test", Key: "test", Status: common.ChannelStatusEnabled}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "test", RemainQuota: tierTestBalance, Status: common.TokenStatusEnabled}).Error)
	service.InitHttpClient()
	sent := make(chan tierTestRequest, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req tierTestRequest
		if err := common.DecodeJson(r.Body, &req); err != nil {
			t.Error(err)
		}
		sent <- req
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(upstream.Close)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	common.SetContextKey(c, constant.ContextKeyChannelType, channel)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: pass})
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: true})
	common.SetContextKey(c, constant.ContextKeyChannelId, 1)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(c, constant.ContextKeyUserId, 1)
	common.SetContextKey(c, constant.ContextKeyTokenId, 1)
	common.SetContextKey(c, constant.ContextKeyTokenKey, "test")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_only"})
	return c, sent
}

func checkTierSettlement(t *testing.T, sent <-chan tierTestRequest, want tierTestRequest, quota, promptTokens int) map[string]any {
	t.Helper()
	require.Len(t, sent, 1)
	require.Equal(t, want, <-sent)
	var user model.User
	var token model.Token
	var logs []model.Log
	require.NoError(t, model.DB.First(&user, 1).Error)
	require.NoError(t, model.DB.First(&token, 1).Error)
	require.NoError(t, model.LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Equal(t, quota, logs[0].Quota)
	require.Equal(t, promptTokens, logs[0].PromptTokens)
	require.Equal(t, tierTestBalance-quota, user.Quota)
	require.Equal(t, tierTestBalance-quota, token.RemainQuota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
	for key, value := range map[string]string{"service_tier": want.ServiceTier, "speed": want.Speed} {
		if value == "" {
			require.NotContains(t, other, key)
		} else {
			require.Equal(t, value, other[key])
		}
	}
	return other
}

func TestServiceTierPassthroughModelBilling(t *testing.T) {
	const body = `{"model":"gpt-4o","service_tier":"priority","messages":[{"role":"user","content":"hi"}]}`
	const response = `{"id":"chatcmpl_test","service_tier":"default","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"total_tokens":100}}`
	saved := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o":1}`))
	for _, tc := range []struct {
		name  string
		pass  bool
		model string
		quota int
	}{
		{"original body", true, "gpt-4o", 170},
		{"mapped body", false, "gpt-5.5", 250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := newTierBillingContext(t, constant.ChannelTypeOpenAI, tc.pass, "/v1/chat/completions", body, response)
			c.Set("model_mapping", `{"gpt-4o":"gpt-5.5"}`)
			var req dto.GeneralOpenAIRequest
			require.NoError(t, common.UnmarshalJsonStr(body, &req))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
			info := relaycommon.GenRelayInfoOpenAI(c, &req)
			info.ForcePreConsume = true
			price, err := helper.ModelPriceHelper(c, info, 10000, &types.TokenCountMeta{})
			require.NoError(t, err)
			require.Nil(t, service.PreConsumeBilling(c, price.QuotaToPreConsume, info))
			require.Equal(t, tc.quota*100, info.Billing.GetPreConsumedQuota())
			require.Nil(t, TextHelper(c, info))
			other := checkTierSettlement(t, sent, tierTestRequest{Model: tc.model, ServiceTier: "priority"}, tc.quota, 100)
			require.Equal(t, "priority", other["requested_service_tier"])
			require.Equal(t, float64(tc.quota)/100, other["service_tier_ratio"])
			if tc.pass {
				require.NotContains(t, other, "is_model_mapped")
				require.NotContains(t, other, "upstream_model_name")
			} else {
				require.Equal(t, tc.model, other["upstream_model_name"])
			}
		})
	}
}

func TestDynamicBillingServiceTierWalletAndLog(t *testing.T) {
	const body = `{"model":"test-dynamic","service_tier":"priority","messages":[{"role":"user","content":"hi"}]}`
	const response = `{"id":"chatcmpl_test","service_tier":"default","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20},"completion_tokens":10,"total_tokens":110}}`
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"test-dynamic":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"test-dynamic":"tier(\"base\", p * 2 + c * 10 + cr * 0.5)"}`,
	}))
	for _, tc := range []struct {
		name        string
		allow       bool
		tier        string
		hold, quota int
	}{
		{"forwarded", true, "priority", 300, 270},
		{"filtered", false, "", 150, 135},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := newTierBillingContext(t, constant.ChannelTypeOpenAI, false, "/v1/chat/completions", body, response)
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: tc.allow})
			var req dto.GeneralOpenAIRequest
			require.NoError(t, common.UnmarshalJsonStr(body, &req))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
			info := relaycommon.GenRelayInfoOpenAI(c, &req)
			info.ForcePreConsume = true
			rates, err := ratio_setting.ParseServiceTierRates(`{"test-dynamic":{"priority":2}}`)
			require.NoError(t, err)
			info.ServiceTierRates = rates
			price, err := helper.ModelPriceHelper(c, info, 100, &types.TokenCountMeta{MaxTokens: 10})
			require.NoError(t, err)
			require.Equal(t, tc.hold, price.QuotaToPreConsume)
			require.Nil(t, service.PreConsumeBilling(c, price.QuotaToPreConsume, info))
			require.Nil(t, TextHelper(c, info))
			other := checkTierSettlement(t, sent, tierTestRequest{Model: req.Model, ServiceTier: tc.tier}, tc.quota, 100)
			require.Equal(t, "priority", other["requested_service_tier"])
			if tc.allow {
				require.Equal(t, 2.0, other["service_tier_ratio"])
			} else {
				require.NotContains(t, other, "service_tier_ratio")
			}
			calc := other["billing_calculation"].(map[string]any)
			require.Equal(t, float64(tc.quota), calc["unrounded_quota"])
			part := calc["parts"].([]any)[0].(map[string]any)
			terms := part["terms"].([]any)
			require.Len(t, terms, 3)
			require.Equal(t, 80.0, terms[0].(map[string]any)["tokens"])
			require.Equal(t, 0.5, terms[2].(map[string]any)["price"])
		})
	}
}

func TestServiceTierOpenRouterClaudeCacheBilling(t *testing.T) {
	const body = `{"model":"anthropic/claude-3.7-sonnet","service_tier":"priority","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`
	const response = `{"id":"chatcmpl_one","model":"anthropic/claude-3.7-sonnet","service_tier":"default","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":80},"completion_tokens":1,"total_tokens":101}}`
	const expr = `param("service_tier") == "priority" ? tier("priority", p * 2 + cr) : tier("standard", p)`
	for _, tc := range []struct {
		name         string
		pass         bool
		loggedPrompt int
	}{
		{"converted", false, 100},
		{"passthrough", true, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := newTierBillingContext(t, constant.ChannelTypeOpenRouter, tc.pass, "/v1/messages", body, response)
			var req dto.ClaudeRequest
			require.NoError(t, common.UnmarshalJsonStr(body, &req))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
			info := relaycommon.GenRelayInfoClaude(c, &req)
			info.ForcePreConsume = true
			info.PriceData = types.PriceData{ModelRatio: 1, CacheRatio: 0.5, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
			info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
				BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
				GroupRatio: 1, QuotaPerUnit: 500000,
			}
			require.Nil(t, service.PreConsumeBilling(c, 10, info))
			require.Nil(t, ClaudeHelper(c, info))
			other := checkTierSettlement(t, sent, tierTestRequest{Model: req.Model, ServiceTier: "priority"}, 60, tc.loggedPrompt)
			require.Equal(t, "priority", other["requested_service_tier"])
			require.Equal(t, "priority", other["matched_tier"])
			require.NotContains(t, other, "service_tier_ratio")
			calc := other["billing_calculation"].(map[string]any)
			require.Equal(t, "explicit", calc["parts"].([]any)[0].(map[string]any)["status"])
			require.Equal(t, 80.0, other["cache_tokens"])
		})
	}
}

func TestServiceTierAnthropicBilling(t *testing.T) {
	const modelName = "claude-opus-5-5"
	const request = `{"model":"claude-opus-5-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}],`
	const priority = `"service_tier":"priority","speed":"fast"`
	const standard = `"service_tier":"standard","speed":"standard"`
	const usage = `{"type":"message","usage":{"input_tokens":100,"cache_read_input_tokens":20,"output_tokens":4,`
	const baseQuota = 100 + 20/2 + 4*3
	rates, err := ratio_setting.ParseServiceTierRates(`{"claude-opus-5-5":{"priority":3}}`)
	require.NoError(t, err)
	fast := tierTestRequest{Model: modelName, ServiceTier: "priority", Speed: "fast"}
	for _, tc := range []struct {
		name       string
		channel    int
		pass       bool
		requested  string
		override   map[string]any
		reported   string
		want       tierTestRequest
		multiplier int
	}{
		{"override after filtering", constant.ChannelTypeAnthropic, false, `"service_tier":"auto"`, map[string]any{"service_tier": "priority", "speed": "fast"}, standard, fast, 6},
		{"filtered despite upgrade", constant.ChannelTypeAnthropic, false, priority, nil, priority, tierTestRequest{Model: modelName}, 1},
		{"passthrough ignores override", constant.ChannelTypePoeAnthropic, true, priority, map[string]any{"service_tier": "standard", "speed": "standard"}, standard, fast, 6},
		{"empty passthrough", constant.ChannelTypeAnthropic, true, `"temperature":0`, nil, priority, tierTestRequest{Model: modelName}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := request + tc.requested + `}`
			c, sent := newTierBillingContext(t, tc.channel, tc.pass, "/v1/messages", body, usage+tc.reported+`}}`)
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{})
			common.SetContextKey(c, constant.ContextKeyChannelParamOverride, tc.override)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, modelName)
			var req dto.ClaudeRequest
			require.NoError(t, common.UnmarshalJsonStr(body, &req))
			info := relaycommon.GenRelayInfoClaude(c, &req)
			info.ServiceTierRates = rates
			info.PriceData = types.PriceData{ModelRatio: 1, CompletionRatio: 3, CacheRatio: 0.5, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
			info.ForcePreConsume = true
			preview := info.PricingPreview(c)
			preview.EstimatePricingOverride()
			require.Equal(t, float64(tc.multiplier), preview.TokenPriceMultiplier())
			require.Nil(t, service.PreConsumeBilling(c, 10, info))
			require.Nil(t, ClaudeHelper(c, info))
			other := checkTierSettlement(t, sent, tc.want, baseQuota*tc.multiplier, 100)
			require.NotNil(t, info.BillingServiceTier())
			require.Equal(t, tc.want.ServiceTier, *info.BillingServiceTier())
			require.Equal(t, 20.0, other["cache_tokens"])
			if req.ServiceTier == "" {
				require.NotContains(t, other, "requested_service_tier")
			} else {
				require.Equal(t, req.ServiceTier, other["requested_service_tier"])
			}
			if tc.multiplier == 1 {
				require.NotContains(t, other, "service_tier_ratio")
				require.NotContains(t, other, "speed_ratio")
			} else {
				require.Equal(t, 3.0, other["service_tier_ratio"])
				require.Equal(t, 2.0, other["speed_ratio"])
			}
		})
	}
}

func TestServiceTierChatToAnthropicSpeed(t *testing.T) {
	const body = `{"model":"claude-opus-5-5","service_tier":"priority","speed":"fast","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`
	const response = `{"type":"message","usage":{"input_tokens":100,"service_tier":"standard","speed":"standard"}}`
	for _, tc := range []struct {
		name  string
		pass  bool
		speed string
		quota int
	}{
		{"converted", false, "", 300},
		{"passthrough", true, "fast", 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := newTierBillingContext(t, constant.ChannelTypeAnthropic, tc.pass, "/v1/chat/completions", body, response)
			req, err := helper.GetAndValidateTextRequest(c, relayconstant.RelayModeChatCompletions)
			require.NoError(t, err)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
			info := relaycommon.GenRelayInfoOpenAI(c, req)
			info.ServiceTierRates, err = ratio_setting.ParseServiceTierRates(`{"claude-opus-5-5":{"priority":3}}`)
			require.NoError(t, err)
			info.PriceData = types.PriceData{ModelRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
			info.ForcePreConsume = true
			require.Nil(t, service.PreConsumeBilling(c, 10, info))
			require.Nil(t, TextHelper(c, info))
			checkTierSettlement(t, sent, tierTestRequest{Model: req.Model, ServiceTier: "priority", Speed: tc.speed}, tc.quota, 100)
		})
	}
}

func TestServiceTierGeminiDecisionBilling(t *testing.T) {
	const body = `{"model":"gemini-decision-1","service_tier":"auto","input":"hello","questions":{"q":{"type":"noul","instructions":"Is this a greeting?"}}}`
	const response = `{"answers":{"q":{"type":"noul","noul":0.99}},"usage":{"total_input_tokens":100}}`
	c, sent := newTierBillingContext(t, constant.ChannelTypeGemini, false, "/v1beta/decisions", body, response)
	req, err := dto.NewGeminiDecisionRequest([]byte(body))
	require.NoError(t, err)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
	common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"service_tier": "priority"})
	info := relaycommon.GenRelayInfoGeminiDecision(c, req)
	info.ServiceTierRates, err = ratio_setting.ParseServiceTierRates(`{"gemini-decision-1":{"priority":3}}`)
	require.NoError(t, err)
	info.ForcePreConsume = true
	info.PriceData = types.PriceData{ModelRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	preview := info.PricingPreview(c)
	preview.EstimatePricingOverride()
	require.Equal(t, 3.0, preview.TokenPriceMultiplier())
	require.Nil(t, service.PreConsumeBilling(c, 10, info))
	require.Nil(t, GeminiDecisionHelper(c, info))
	other := checkTierSettlement(t, sent, tierTestRequest{Model: req.Model, ServiceTier: "priority"}, 300, 100)
	require.Equal(t, "auto", other["requested_service_tier"])
}

func TestServiceTierGeminiAudioBilling(t *testing.T) {
	const body = `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"audio/wav","data":"AA=="}}]}]}`
	const response = `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"totalTokenCount":1000,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":1000}]}}`
	withTier := `{"service_tier":"priority",` + body[1:]
	rates, err := ratio_setting.ParseServiceTierRates(`{"gemini-2.5-flash":{"priority":3}}`)
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		body  string
		pass  bool
		tier  string
		quota int
	}{
		{"override", body, false, "priority", 1500},
		{"passthrough", withTier, true, "priority", 1500},
		{"structured conversion", withTier, false, "", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := newTierBillingContext(t, constant.ChannelTypeGemini, tc.pass, "/v1beta/models/gemini-2.5-flash:generateContent", tc.body, response)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "gemini-2.5-flash")
			if tc.body == body {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"service_tier": "priority"})
			}
			var req dto.GeminiChatRequest
			require.NoError(t, common.UnmarshalJsonStr(tc.body, &req))
			info := relaycommon.GenRelayInfoGemini(c, &req)
			info.ServiceTierRates = rates
			info.ForcePreConsume = true
			info.PriceData = types.PriceData{ModelRatio: 0.15, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
			preview := info.PricingPreview(c)
			preview.EstimatePricingOverride()
			require.Equal(t, tc.tier, preview.UpstreamServiceTier)
			require.Nil(t, service.PreConsumeBilling(c, 100, info))
			require.Nil(t, GeminiHelper(c, info))
			other := checkTierSettlement(t, sent, tierTestRequest{ServiceTier: tc.tier}, tc.quota, 1000)
			if tc.body == body {
				require.NotContains(t, other, "requested_service_tier")
			} else {
				require.Equal(t, "priority", other["requested_service_tier"])
			}
			if tc.tier != "" {
				require.Equal(t, 3.0, other["service_tier_ratio"])
			}
			require.Equal(t, float64(tc.quota)/500, other["audio_input_price"])
			require.Equal(t, 1000.0, other["audio_input_token_count"])
		})
	}
}

func TestTextHelperRejectsChatCompletionsWhenOpenAIChannelDisablesIt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(nil))
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelId, 7)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{DisableChatCompletions: true})

	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeChatCompletions,
		OriginModelName: "gpt-4o",
		Request:         &dto.GeneralOpenAIRequest{Model: "gpt-4o"},
	}

	apiErr := TextHelper(c, info)

	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodeChatCompletionsDisabled, apiErr.GetErrorCode())
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	require.True(t, types.IsSkipRetryError(apiErr))
	require.False(t, types.IsChannelError(apiErr))
}
