package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDoubaoTaskServiceTierSubmit(t *testing.T) {
	oldDB, oldPrices := model.DB, ratio_setting.ModelPrice2JSONString()
	oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		model.DB = oldDB
		common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
		_ = sqlDB.Close()
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices))
	})
	model.DB = db
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	require.NoError(t, db.AutoMigrate(&model.User{}))
	service.InitHttpClient()
	// NOTE: The video input discount reduces 2300 to 1400 before service tier pricing.
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"doubao-seedance-2-0-260128":0.0046}`))
	rates, err := ratio_setting.ParseServiceTierRates(`{"mapped-model":{"flex":0.58,"express":1.5,"burst":{"input":2,"output":3}}}`)
	require.NoError(t, err)
	for i, tc := range []struct {
		name     string
		channel  int
		response string
		tier     string
		quota    int
	}{
		{"preserve request", constant.ChannelTypeDoubaoVideo, `{"id":"up"}`, "flex", 812},
		{"replace request", constant.ChannelTypeVolcEngine, `{"id":"up","service_tier":"express"}`, "express", 2100},
		{"unconfigured tier", constant.ChannelTypeDoubaoVideo, `{"id":"up","service_tier":"default"}`, "default", 1400},
		{"single base uses input", constant.ChannelTypeDoubaoVideo, `{"id":"up","service_tier":"burst"}`, "burst", 2800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var sent map[string]any
				assert.NoError(t, common.DecodeJson(r.Body, &sent))
				assert.Equal(t, "FLEX", sent["service_tier"])
				assert.Equal(t, "mapped-model", sent["model"])
				_, _ = io.WriteString(w, tc.response)
			}))
			defer upstream.Close()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"doubao-seedance-2-0-260128","prompt":"video","metadata":{"service_tier":"FLEX","content":[{"type":"video_url"}]}}`))
			c.Request.Header.Set("Content-Type", "application/json")
			defer common.CleanupBodyStorage(c)
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channel)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			c.Set("model_mapping", `{"doubao-seedance-2-0-260128":"mapped-model"}`)
			require.NoError(t, db.Create(&model.User{Id: i + 1, Username: tc.tier, AffCode: tc.tier, Quota: 10000}).Error)
			info := &relaycommon.RelayInfo{
				TaskRelayInfo:    &relaycommon.TaskRelayInfo{},
				OriginModelName:  "doubao-seedance-2-0-260128",
				ServiceTierRates: rates,
				UserId:           i + 1,
				UsingGroup:       "default",
				IsPlayground:     true,
			}
			info.UserSetting.BillingPreference = "wallet_only"
			result, taskErr := RelayTaskSubmit(c, info)
			require.Nil(t, taskErr)
			require.True(t, info.PriceData.UsePrice)
			require.Equal(t, 812, info.Billing.GetPreConsumedQuota())
			require.Equal(t, 1400, result.ServiceTier.BaseQuota)
			require.Equal(t, "flex", result.ServiceTier.Requested)
			require.Equal(t, tc.tier, result.ServiceTier.Name)
			require.Equal(t, tc.quota, result.Quota)
			require.Equal(t, result.Quota, info.PriceData.Quota)
			require.NoError(t, info.Billing.Settle(result.Quota))
			balance, err := model.GetUserQuota(info.UserId, false)
			require.NoError(t, err)
			require.Equal(t, 10000-tc.quota, balance)
			poll, err := GetTaskAdaptor(result.Platform).ParseTaskResult([]byte(`{"status":"succeeded","service_tier":"express","usage":{"total_tokens":100}}`))
			require.NoError(t, err)
			require.Equal(t, "express", poll.ServiceTier)
			require.Equal(t, 100, poll.TotalTokens)
		})
	}
}
