package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekSearchCrossGroupReservation(t *testing.T) {
	initModelListColumnNames(t)
	db := setupBillingTest(t)
	token := seedBillingToken(t, db, "retry-key", func(token *model.Token) { token.RemainQuota = billingTestUserQuota })
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		UserId: token.UserId, TokenId: token.Id, TokenKey: token.Key,
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
		PriceData:   types.PriceData{ModelPrice: 0.001, UsePrice: true},
	}
	require.Nil(t, service.ReserveDeepSeekSearchQuota(ctx, info))
	require.Nil(t, info.Billing)
	for _, ratio := range []float64{1, 2, 1} {
		info.PriceData.GroupRatioInfo.GroupRatio = ratio
		require.Nil(t, service.ReserveDeepSeekSearchQuota(ctx, info))
		require.Equal(t, int(500*ratio), info.PriceData.Quota)
	}
	require.Equal(t, 1000, info.Billing.GetPreConsumedQuota())
	info.PriceData.GroupRatioInfo.GroupRatio = 20
	apiErr := service.ReserveDeepSeekSearchQuota(ctx, info)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	require.NoError(t, service.SettleBilling(ctx, info, 0))
	var user model.User
	require.NoError(t, db.First(&user, token.UserId).Error)
	require.Equal(t, billingTestUserQuota, user.Quota)
	require.NoError(t, db.First(token, token.Id).Error)
	require.Equal(t, billingTestUserQuota, token.RemainQuota)
}

func TestDeepSeekSearchRelay(t *testing.T) {
	prices, groups := ratio_setting.ModelPrice2JSONString(), ratio_setting.GroupRatio2JSONString()
	logConsume, logErrors, export, retries := common.LogConsumeEnabled, constant.ErrorLogEnabled, common.DataExportEnabled, common.RetryTimes
	oldDB, oldLogDB := model.DB, model.LOG_DB
	initModelListColumnNames(t)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.LogConsumeEnabled, constant.ErrorLogEnabled, common.DataExportEnabled, common.RetryTimes = logConsume, logErrors, export, retries
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(groups))
	})
	common.LogConsumeEnabled, constant.ErrorLogEnabled, common.DataExportEnabled, common.RetryTimes = true, true, false, 0
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"double":2,"free":0}`))
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	const request = `{ "query":"private-query", "count":50, "need_content":false, "ori_question":null, "future":0 }`
	const hit = `{ "results":[{"title":"private-result"}], "extra":true }`
	const empty = `{"results":[]}`
	for _, tc := range []struct {
		name           string
		response       string
		upstreamStatus int
		wantStatus     int
		calls          int32
		count          int
		quota          int
		group          string
		subscription   bool
		trusted        bool
		noPrice        bool
		tiered         bool
		wrongChannel   bool
		insufficient   bool
	}{
		{name: "hit", response: hit, wantStatus: 200, calls: 1, count: 1, quota: 500},
		{name: "many hits", response: `{"results":[` + strings.Repeat(`{},`, 49) + `{}]}`, wantStatus: 200, calls: 1, count: 50, quota: 500},
		{name: "empty", response: empty, wantStatus: 200, calls: 1},
		{name: "special group", group: "double", response: hit, wantStatus: 200, calls: 1, count: 1, quota: 1000},
		{name: "free group", group: "free", response: hit, wantStatus: 200, calls: 1, count: 1},
		{name: "trusted wallet", trusted: true, response: hit, wantStatus: 200, calls: 1, count: 1, quota: 500},
		{name: "subscription", subscription: true, response: hit, wantStatus: 200, calls: 1, count: 1, quota: 500},
		{name: "subscription empty", subscription: true, response: empty, wantStatus: 200, calls: 1},
		{name: "missing price", noPrice: true, wantStatus: 400},
		{name: "tiered billing", tiered: true, wantStatus: 400},
		{name: "insufficient balance", insufficient: true, wantStatus: 403},
		{name: "wrong channel", wrongChannel: true, wantStatus: 500},
		{name: "invalid response", response: `{"results":null}`, wantStatus: 502, calls: 1},
		{name: "bad request", upstreamStatus: 400, wantStatus: 400, calls: 1},
		{name: "upstream error", upstreamStatus: 500, wantStatus: 500, calls: 1},
		{name: "timeout", upstreamStatus: 504, wantStatus: 504, calls: 1},
		{name: "rate limit retry", upstreamStatus: 429, response: hit, wantStatus: 200, calls: 2, count: 1, quota: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupBillingTest(t)
			require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}, &model.TokenStatsCache{}))
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			price := `{"deepseek-search":0.001}`
			if tc.noPrice {
				price = `{}`
			}
			if tc.tiered {
				withTieredBillingConfig(t, map[string]string{constant.DeepSeekSearchModel: "tiered_expr"}, map[string]string{constant.DeepSeekSearchModel: `tier("base", p * 3)`})
			}
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(price))
			balance := billingTestUserQuota
			if tc.trusted {
				balance = common.GetTrustQuota() + 1000
			}
			if tc.insufficient {
				balance = 100
			}
			require.NoError(t, db.Model(&model.User{}).Where("id = ?", 1).Update("quota", balance).Error)
			token := seedBillingToken(t, db, "search-token", func(token *model.Token) { token.RemainQuota = balance })
			channel := model.Channel{Name: "search", Key: "upstream-key", Type: constant.ChannelTypeDeepSeek}
			if tc.wrongChannel {
				channel.Type = constant.ChannelTypeOpenAI
			}
			require.NoError(t, db.Create(&channel).Error)
			setting := dto.UserSetting{BillingPreference: "wallet_only", QuotaWarningThreshold: 1, AcceptUnsetRatioModel: true}
			if tc.subscription {
				setting.BillingPreference = "subscription_only"
				require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
				require.NoError(t, db.Create(&model.SubscriptionPlan{Id: 801, Title: "search plan"}).Error)
				require.NoError(t, db.Create(&model.UserSubscription{UserId: 1, PlanId: 801, Status: "active", EndTime: time.Now().Add(time.Hour).Unix(), AmountTotal: 8000}).Error)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				assert.Equal(t, "POST", r.Method)
				assert.Equal(t, "/v1/tools/search", r.URL.Path)
				assert.Equal(t, "Bearer upstream-key", r.Header.Get("Authorization"))
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.Equal(t, request, string(body))
				w.Header().Set("Content-Type", "application/json")
				if attempt == 1 && tc.upstreamStatus != 0 {
					w.WriteHeader(tc.upstreamStatus)
					_, _ = io.WriteString(w, `{"error":{"message":"invalid private-query"}}`)
					return
				}
				w.Header().Set("X-Request-Id", "search-id")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, constant.DeepSeekSearchPath, strings.NewReader(request))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.Header.Set("Authorization", "Bearer client-token")
			defer common.CleanupBodyStorage(c)
			c.Set("id", token.UserId)
			c.Set("token_id", token.Id)
			c.Set("token_key", token.Key)
			c.Set("token_quota", token.RemainQuota)
			c.Set("token_name", token.Name)
			c.Set("group", common.GetStringIfEmpty(tc.group, "default"))
			c.Set("user_setting", setting)
			c.Set("channel_id", channel.Id)
			c.Set("channel_type", channel.Type)
			c.Set("channel_key", channel.Key)
			c.Set("channel_setting", dto.ChannelSettings{RetryOn429: 1})
			c.Set("base_url", server.URL+"/")
			c.Set("original_model", constant.DeepSeekSearchModel)
			Relay(c, types.RelayFormatDeepSeekSearch)
			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			require.Equal(t, tc.calls, calls.Load())
			walletCharge := tc.quota
			if tc.subscription {
				walletCharge = 0
				var sub model.UserSubscription
				require.NoError(t, db.First(&sub).Error)
				require.EqualValues(t, tc.quota, sub.AmountUsed)
			}
			require.Eventually(t, func() bool {
				var user model.User
				var key model.Token
				return db.First(&user, 1).Error == nil && db.First(&key, token.Id).Error == nil && user.Quota == balance-walletCharge && key.RemainQuota == balance-tc.quota && key.UsedQuota == tc.quota
			}, 2*time.Second, 5*time.Millisecond)
			var user model.User
			require.NoError(t, db.First(&user, 1).Error)
			require.Equal(t, billingTestUserUsed+tc.quota, user.UsedQuota)
			require.NoError(t, db.First(&channel, channel.Id).Error)
			require.EqualValues(t, tc.quota, channel.UsedQuota)
			var logs []model.Log
			require.NoError(t, db.Order("id").Find(&logs).Error)
			for _, entry := range logs {
				require.NotContains(t, entry.Content+entry.Other, "private-")
				require.NotContains(t, entry.Content+entry.Other, channel.Key)
			}
			if tc.wantStatus != 200 {
				require.Zero(t, user.RequestCount)
				if tc.calls > 0 || tc.wrongChannel {
					require.Len(t, logs, 1)
					require.Equal(t, model.LogTypeError, logs[0].Type)
				} else {
					require.Empty(t, logs)
				}
				return
			}
			require.Equal(t, tc.response, recorder.Body.String())
			require.Equal(t, 1, user.RequestCount)
			require.Len(t, logs, int(tc.calls))
			if tc.calls == 2 {
				require.Zero(t, logs[0].Quota)
			}
			entry := logs[len(logs)-1]
			require.Equal(t, model.LogTypeConsume, entry.Type)
			require.Equal(t, constant.DeepSeekSearchModel, entry.ModelName)
			require.Equal(t, tc.quota, entry.Quota)
			require.Equal(t, "search-id", entry.UpstreamRequestId)
			require.Zero(t, entry.PromptTokens+entry.CompletionTokens)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(entry.Other, &other))
			require.Equal(t, constant.DeepSeekSearchPath, other["request_path"])
			require.EqualValues(t, tc.count, other["result_count"])
			if tc.count == 0 {
				require.EqualValues(t, 500, other["refunded_quota"])
			}
			if tc.trusted {
				require.Zero(t, other["pre_consumed_quota"])
			}
		})
	}
}
