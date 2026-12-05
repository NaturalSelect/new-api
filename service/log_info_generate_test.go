package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newLogInfoContext(socketTurn *relaycommon.ResponsesSocketTurn) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	if socketTurn != nil {
		request = request.WithContext(relaycommon.AttachResponsesSocketTurn(context.Background(), socketTurn))
	}
	c.Request = request
	return c
}

func TestGenerateTextOtherInfoRecordsTheResponsesWebSocket(t *testing.T) {
	tests := []struct {
		name         string
		socketTurn   *relaycommon.ResponsesSocketTurn
		upstreamOnWS bool
		want         any
	}{
		{"a request over HTTP records nothing", nil, false, nil},
		{"a socket turn sent upstream over HTTP records the client side only", &relaycommon.ResponsesSocketTurn{}, false, "client"},
		{"a socket turn sent upstream over a websocket records both sides", &relaycommon.ResponsesSocketTurn{}, true, "client_and_upstream"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamWebSocket: tc.upstreamOnWS}}

			other := GenerateTextOtherInfo(newLogInfoContext(tc.socketTurn), info, 1, 1, 1, 0, 0, 0, 1)

			require.Equal(t, tc.want, other["responses_ws"])
			require.NotContains(t, other, "ws", "the ws key is how Realtime audio logs are told apart")
		})
	}
}

func TestGenerateTextOtherInfoRecordsHowAContinuationWentUpstream(t *testing.T) {
	for _, mode := range []string{relaycommon.UpstreamContinuationIncremental, relaycommon.UpstreamContinuationFull} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamContinuation: mode}}

		other := GenerateTextOtherInfo(newLogInfoContext(nil), info, 1, 1, 1, 0, 0, 0, 1)

		require.Equal(t, mode, other["continuation"])
	}

	other := GenerateTextOtherInfo(newLogInfoContext(nil), &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, 1, 1, 1, 0, 0, 0, 1)
	require.NotContains(t, other, "continuation")
}

func TestGenerateClaudeOtherInfoKeepsTheContinuation(t *testing.T) {
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamContinuation: relaycommon.UpstreamContinuationIncremental}}

	other := GenerateClaudeOtherInfo(newLogInfoContext(nil), info, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1)

	require.Equal(t, relaycommon.UpstreamContinuationIncremental, other["continuation"])
}
