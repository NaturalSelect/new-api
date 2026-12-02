package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPinnedResponsesSocketChannelIgnoresRequestsWithoutLiveUpstreamSocket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := relaycommon.NewResponsesUpstreamSocket()
	defer upstream.Close()

	tests := []struct {
		name string
		ctx  context.Context
	}{
		{name: "plain http request", ctx: context.Background()},
		{name: "socket turn without upstream connection", ctx: relaycommon.AttachResponsesSocketTurn(context.Background(), &relaycommon.ResponsesSocketTurn{Upstream: upstream})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(tt.ctx)

			channel, group := pinnedResponsesSocketChannel(c, "gpt-5", "default")

			require.Nil(t, channel)
			require.Empty(t, group)
		})
	}
}
