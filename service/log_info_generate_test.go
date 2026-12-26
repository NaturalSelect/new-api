package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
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

func TestStreamLogTiming(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 1000)
	seedChannel(t, 1)
	for _, tc := range []struct {
		startOffset, firstToken, duration time.Duration
	}{
		{100 * time.Millisecond, 1400 * time.Millisecond, 1600 * time.Millisecond},
		{500 * time.Millisecond, 1400 * time.Millisecond, 1600 * time.Millisecond},
		{100 * time.Millisecond, 400 * time.Millisecond, 600 * time.Millisecond},
		{900 * time.Microsecond, 1_999_200 * time.Microsecond, 1_999_400 * time.Microsecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			ctx := newLogInfoContext(nil)
			time.Sleep(tc.startOffset)
			info := relaycommon.GenRelayInfoResponses(ctx, &dto.OpenAIResponsesRequest{})
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: 1}
			info.UserId = 1
			info.IsStream = true
			time.Sleep(tc.firstToken)
			info.SetFirstResponseTime()
			time.Sleep(tc.duration - tc.firstToken)
			PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 1, CompletionTokens: 1}, nil)

			log := getLastLog(t)
			require.NotNil(t, log)
			require.Equal(t, int(tc.duration/time.Second), log.UseTime)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
			require.EqualValues(t, tc.duration.Milliseconds(), other["use_time_ms"])
			require.EqualValues(t, tc.firstToken.Milliseconds(), other["frt"])
		})
	}
}

func TestStreamLogOmitsUnmeasuredFirstResponse(t *testing.T) {
	ctx := newLogInfoContext(nil)
	info := relaycommon.GenRelayInfoResponses(ctx, &dto.OpenAIResponsesRequest{})
	info.ChannelMeta = &relaycommon.ChannelMeta{}
	info.IsStream = true
	other := GenerateTextOtherInfo(ctx, info, 1, 1, 1, 0, 0, 0, 1)
	require.NotContains(t, other, "frt")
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
