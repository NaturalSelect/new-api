package codex

import (
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSetupRequestHeaderSelectsOpenAIBetaByTransport(t *testing.T) {
	tests := []struct {
		name      string
		handshake bool
		want      string
	}{
		{name: "http request", handshake: false, want: "responses=experimental"},
		{name: "websocket handshake", handshake: true, want: "responses_websockets=2026-02-06"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				ChannelMeta:             &relaycommon.ChannelMeta{ApiKey: `{"access_token":"token","account_id":"account"}`},
				IsStream:                true,
				UpstreamSocketHandshake: tt.handshake,
			}

			header := http.Header{}
			require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, &header, info))

			require.Equal(t, tt.want, header.Get("OpenAI-Beta"))
			require.Equal(t, "Bearer token", header.Get("Authorization"))
			require.Equal(t, "account", header.Get("chatgpt-account-id"))
		})
	}
}
