package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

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
		{name: "masking requires a token ID", path: "/pg/chat/completions", userID: 1, playground: true, masking: true, wantDenied: true},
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
				require.NotNil(t, err)
				require.Equal(t, http.StatusUnauthorized, err.StatusCode)
			} else {
				require.Nil(t, err)
			}
		})
	}
}
