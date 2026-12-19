package controller

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestServiceTierSyncAPI(t *testing.T) {
	update := setupLogOptions(t)
	manual := ratio_setting.ServiceTierRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(manual))
		require.NoError(t, ratio_setting.UpdateServiceTierSyncByJSONString(`{"rates":{}}`))
	})
	require.True(t, update("ServiceTierRatio", `{"gpt-*":{"fast":4}}`))
	require.False(t, update(ratio_setting.ServiceTierSyncOption, `{"rates":{}}`))
	call := func(handler gin.HandlerFunc, body string, success bool) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
		handler(c)
		var response struct {
			Success bool            `json:"success"`
			Data    json.RawMessage `json:"data"`
			Message string          `json:"message"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
		require.Equal(t, success, response.Success, "%s: %s", body, response.Message)
		return string(response.Data)
	}
	require.JSONEq(t, `{"rates":{},"schedule":null}`, call(GetServiceTierSync, "", true))
	for _, body := range []string{`{}`, `{"source":"newapi","models":["a"]}`, `{"source":"openai","models":["*"]}`, `{"source":"other","models":["m"]}`, `{"source":"openai","channel_id":5,"models":["x"]}`, `{"source":"openrouter","models":[` + strings.Repeat(`"a",`, 50) + `"b"]}`} {
		call(PreviewServiceTierSync, body, false)
	}
	const plan = `{"source":"openrouter","interval_hours":3,"pairs":[{"model":"gpt-5","tier":"flex"}]}`
	const rates = `{"gpt-5":{"flex":{"input":0.5,"output":0.6,"cache_read":0.5,"cache_write":0.5}}}`
	const expected = `{"rates":` + rates + `,"schedule":` + plan + `}`
	require.JSONEq(t, expected, call(ApplyServiceTierSync, `{"rates":{" GPT-5 ":{" Flex ":{"input":0.5,"output":0.6}}},"schedule":`+plan+`}`, true))
	frozen := ratio_setting.CurrentServiceTierRates()
	for _, body := range []string{`{}`, `{"rates":{"*":{"fast":2}}}`, `{"rates":{"x":{"fast":0}}}`, `{"rates":{"x":{"fast":{"input":1,"output":null}}}}`, `{"rates":{"x":{"extra":2},"gpt-5":{"fast":2}}}`, `{"remove":[{"model":"x","tier":"*"}]}`, `{"schedule":{}}`, `{"schedule":{"source":"openai","interval_hours":1,"pairs":[{"model":"x","tier":"flex"}]}}`, strings.Replace(expected, `"interval_hours":3`, `"interval_hours":169`, 1), strings.Replace(expected, `"interval_hours":3`, `"interval_hours":0`, 1)} {
		call(ApplyServiceTierSync, body, false)
		require.Same(t, frozen, ratio_setting.CurrentServiceTierRates())
	}
	require.NoError(t, ratio_setting.UpdateServiceTierSyncByJSONString(`{"rates":{}}`))
	model.InitOptionMap()
	require.JSONEq(t, expected, call(GetServiceTierSync, "", true))
	require.Equal(t, 0.6, ratio_setting.CurrentServiceTierRates().ConfiguredTiers("gpt-5")["flex"].Output)
	call(ApplyServiceTierSync, `{"rates":{"m":{"burst":3}}}`, true)
	require.JSONEq(t, expected, call(ApplyServiceTierSync, `{"remove":[{"model":"m","tier":"burst"}]}`, true))
	require.JSONEq(t, `{"rates":`+rates+`,"schedule":null}`, call(ApplyServiceTierSync, `{"schedule":null}`, true))
	call(ApplyServiceTierSync, `{"schedule":`+plan+`}`, true)
	require.JSONEq(t, `{"rates":{},"schedule":null}`, call(ApplyServiceTierSync, `{"remove":[{"model":"gpt-5","tier":"flex"}]}`, true))
	require.JSONEq(t, `{"gpt-*":{"fast":4}}`, ratio_setting.ServiceTierRatio2JSONString())
}
