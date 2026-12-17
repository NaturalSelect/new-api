package service

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func playgroundMaskingContext(userID int) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/pg/chat/completions", nil)
	c.Set("id", userID)
	c.Set("token_id", 0)
	common.SetContextKey(c, constant.ContextKeyPlaygroundToken, true)
	return c
}

func TestPlaygroundDataMaskingSetting(t *testing.T) {
	previousRedis := common.RedisEnabled
	previousSetting := operation_setting.IsPlaygroundDataMaskingEnabled()
	t.Cleanup(func() {
		common.RedisEnabled = previousRedis
		operation_setting.GetPlaygroundSetting().DataMaskingEnabled = previousSetting
	})
	const key = "playground_setting.data_masking_enabled"
	require.Equal(t, "false", config.GlobalConfig.ExportAllConfigs()[key])
	for _, redis := range []bool{false, true} {
		common.RedisEnabled = redis
		for _, want := range []bool{true, false} {
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{key: strconv.FormatBool(want)}))
			c := playgroundMaskingContext(7)
			enabled, err := ResolveTokenDataMasking(c, types.RelayFormatOpenAI, relayconstant.Path2RelayMode(c.Request.URL.Path))
			require.Nil(t, err)
			require.Equal(t, want, enabled)
			require.Equal(t, want, common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled))

			image := playgroundMaskingContext(7)
			image.Request.URL.Path = "/pg/images/generations"
			enabled, err = ResolveTokenDataMasking(image, types.RelayFormatOpenAIImage, relayconstant.Path2RelayMode(image.Request.URL.Path))
			require.Nil(t, err)
			require.False(t, enabled)
		}
		_, err := ResolveTokenDataMasking(playgroundMaskingContext(0), types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions)
		require.NotNil(t, err)
		require.Equal(t, http.StatusUnauthorized, err.StatusCode)
	}
}

func TestPlaygroundMaskingIsolatedByUserAndToken(t *testing.T) {
	initTestMaskingRoot(t)
	const format = types.RelayFormatOpenAI
	first, err := NewRelayMaskingForRequest(playgroundMaskingContext(7), format)
	require.NoError(t, err)
	const text = "192.0.2.23"
	masked, changed, err := first.MaskRequestBody([]byte(`{"messages":[{"role":"user","content":"` + text + `"}]}`))
	require.NoError(t, err)
	require.True(t, changed)
	require.NotContains(t, string(masked), text)
	placeholder := gjson.GetBytes(masked, "messages.0.content").String()
	response := []byte(`{"choices":[{"message":{"content":"` + placeholder + `"}}]}`)

	same, err := NewRelayMaskingForRequest(playgroundMaskingContext(7), format)
	require.NoError(t, err)
	restored, changed := same.RestoreResponseBody(response)
	require.True(t, changed)
	require.Equal(t, text, gjson.GetBytes(restored, "choices.0.message.content").String())

	other, err := NewRelayMaskingForRequest(playgroundMaskingContext(8), format)
	require.NoError(t, err)
	api, _ := gin.CreateTestContext(httptest.NewRecorder())
	api.Set("token_id", 7)
	token, err := NewRelayMaskingForRequest(api, format)
	require.NoError(t, err)
	for _, scope := range []*RelayMasking{other, token} {
		out, changed := scope.RestoreResponseBody(response)
		require.False(t, changed)
		require.Equal(t, response, out)
	}
}

func TestResolveTokenDataMaskingWithRedis(t *testing.T) {
	previous := common.RedisEnabled
	common.RedisEnabled = true
	t.Cleanup(func() { common.RedisEnabled = previous })

	for _, tc := range []struct {
		name       string
		path       string
		userID     int
		playground bool
		masking    bool
		wantDenied bool
	}{
		{name: "playground temporary token", path: "/pg/chat/completions", userID: 1, playground: true},
		{name: "playground without user", path: "/pg/chat/completions", playground: true, wantDenied: true},
		{name: "API masking requires a token ID", path: "/v1/chat/completions", userID: 1, masking: true, wantDenied: true},
		{name: "path alone is insufficient", path: "/pg/chat/completions", userID: 1, wantDenied: true},
		{name: "missing API token", path: "/v1/chat/completions", userID: 1, wantDenied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			c.Set("id", tc.userID)
			c.Set("token_id", 0)
			common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, tc.masking)
			if tc.playground {
				common.SetContextKey(c, constant.ContextKeyPlaygroundToken, true)
			}

			enabled, err := ResolveTokenDataMasking(c, types.RelayFormatOpenAI, relayconstant.Path2RelayMode(tc.path))
			require.False(t, enabled)
			if tc.wantDenied {
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled))
				require.NotNil(t, err)
				require.Equal(t, http.StatusUnauthorized, err.StatusCode)
			} else {
				require.Nil(t, err)
			}
		})
	}
}
