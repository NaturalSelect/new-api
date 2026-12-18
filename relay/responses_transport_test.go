package relay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

type fakeTransportAdaptor struct {
	channel.Adaptor
	url         string
	httpCalls   int
	httpPayload *http.Response
}

func (a *fakeTransportAdaptor) GetRequestURL(*relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}

func (a *fakeTransportAdaptor) SetupRequestHeader(*gin.Context, *http.Header, *relaycommon.RelayInfo) error {
	return nil
}

func (a *fakeTransportAdaptor) DoRequest(*gin.Context, *relaycommon.RelayInfo, io.Reader) (any, error) {
	a.httpCalls++
	return a.httpPayload, nil
}

func newTransportTestContext(turn *relaycommon.ResponsesSocketTurn) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := context.Background()
	if turn != nil {
		ctx = relaycommon.AttachResponsesSocketTurn(ctx, turn)
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
	return c
}

func newTransportTestInfo(apiType int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 3, ApiKey: "sk-test", ApiType: apiType, ChannelSetting: dto.ChannelSettings{ResponsesWebSocketEnabled: true}},
		RelayMode:   relayconstant.RelayModeResponses,
		IsStream:    true,
	}
}

func newSocketUpstreamURL(t *testing.T) string {
	t.Helper()
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed"}`))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestChatViaResponsesRetainsOnlyAllowedServiceTier(t *testing.T) {
	for _, tc := range []struct {
		allowed  bool
		override map[string]any
		want     string
	}{
		{false, nil, ""},
		{true, nil, "priority"},
		{false, map[string]any{"service_tier": "flex"}, "flex"},
	} {
		info := newTransportTestInfo(appconstant.APITypeOpenAI)
		info.ChannelType = appconstant.ChannelTypeOpenAI
		info.ChannelOtherSettings.AllowServiceTier = tc.allowed
		info.ParamOverride = tc.override
		info.IsStream = false
		adaptor := &fakeTransportAdaptor{
			Adaptor:     GetAdaptor(info.ApiType),
			httpPayload: &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"output":[],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`))},
		}
		req := &dto.GeneralOpenAIRequest{Model: "gpt-5.4", ServiceTier: []byte(`"priority"`), Messages: []dto.Message{{Role: "user", Content: "hi"}}}
		_, apiErr := chatCompletionsViaResponses(newTransportTestContext(nil), info, adaptor, req)
		require.Nil(t, apiErr)
		require.Equal(t, 1, adaptor.httpCalls)
		require.Equal(t, tc.want, info.UpstreamServiceTier)
	}
}

func TestSendResponsesRequestUsesHTTPOutsideSocketSessions(t *testing.T) {
	adaptor := &fakeTransportAdaptor{httpPayload: &http.Response{StatusCode: http.StatusOK}}

	resp, apiErr := sendResponsesRequest(newTransportTestContext(nil), newTransportTestInfo(appconstant.APITypeOpenAI), adaptor, strings.NewReader(`{}`))

	require.Nil(t, apiErr)
	require.Same(t, adaptor.httpPayload, resp)
	require.Equal(t, 1, adaptor.httpCalls)
}

func TestSendResponsesRequestUsesHTTPForChannelsWithoutUpstreamSocket(t *testing.T) {
	adaptor := &fakeTransportAdaptor{httpPayload: &http.Response{StatusCode: http.StatusOK}}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), newTransportTestInfo(appconstant.APITypeAnthropic), adaptor, strings.NewReader(`{}`))

	require.Nil(t, apiErr)
	require.Same(t, adaptor.httpPayload, resp)
	require.Equal(t, 1, adaptor.httpCalls)
}

func TestSendResponsesRequestRejectsWarmupWithoutUpstreamSocket(t *testing.T) {
	adaptor := &fakeTransportAdaptor{httpPayload: &http.Response{StatusCode: http.StatusOK}}
	generate := false
	turn := &relaycommon.ResponsesSocketTurn{Generate: &generate, Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), newTransportTestInfo(appconstant.APITypeAnthropic), adaptor, strings.NewReader(`{}`))

	require.Nil(t, resp)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.True(t, types.IsSkipRetryError(apiErr))
	require.Zero(t, adaptor.httpCalls)
}

func TestSendResponsesRequestFallsBackToHTTPWhenUpstreamSocketDialFails(t *testing.T) {
	plainHTTP := httptest.NewServer(http.NotFoundHandler())
	defer plainHTTP.Close()
	adaptor := &fakeTransportAdaptor{url: plainHTTP.URL, httpPayload: &http.Response{StatusCode: http.StatusOK}}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), newTransportTestInfo(appconstant.APITypeOpenAI), adaptor, strings.NewReader(`{}`))

	require.Nil(t, apiErr)
	require.Same(t, adaptor.httpPayload, resp)
	require.Equal(t, 1, adaptor.httpCalls)
}

func TestSendResponsesRequestUsesHTTPWhenChannelDisablesUpstreamSocket(t *testing.T) {
	for _, apiType := range []int{appconstant.APITypeOpenAI, appconstant.APITypeCodex} {
		adaptor := &fakeTransportAdaptor{url: newSocketUpstreamURL(t), httpPayload: &http.Response{StatusCode: http.StatusOK}}
		turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
		info := newTransportTestInfo(apiType)
		info.ChannelSetting.ResponsesWebSocketEnabled = false

		resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), info, adaptor, strings.NewReader(`{}`))

		require.Nil(t, apiErr)
		require.Same(t, adaptor.httpPayload, resp)
		require.Equal(t, 1, adaptor.httpCalls)
		_, pinned := turn.Upstream.GetPinnedChannelID()
		require.False(t, pinned)
		turn.Upstream.Close()
	}
}

func TestSendResponsesRequestRejectsWarmupWhenChannelDisablesUpstreamSocket(t *testing.T) {
	adaptor := &fakeTransportAdaptor{url: newSocketUpstreamURL(t), httpPayload: &http.Response{StatusCode: http.StatusOK}}
	generate := false
	turn := &relaycommon.ResponsesSocketTurn{Generate: &generate, Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()
	info := newTransportTestInfo(appconstant.APITypeOpenAI)
	info.ChannelSetting.ResponsesWebSocketEnabled = false

	resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), info, adaptor, strings.NewReader(`{}`))

	require.Nil(t, resp)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Zero(t, adaptor.httpCalls)
}

func TestSendResponsesRequestUsesUpstreamSocketWhenAvailable(t *testing.T) {
	for _, apiType := range []int{appconstant.APITypeOpenAI, appconstant.APITypeCodex} {
		adaptor := &fakeTransportAdaptor{url: newSocketUpstreamURL(t), httpPayload: &http.Response{StatusCode: http.StatusOK}}
		turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}

		resp, apiErr := sendResponsesRequest(newTransportTestContext(turn), newTransportTestInfo(apiType), adaptor, strings.NewReader(`{"model":"gpt-5"}`))

		require.Nil(t, apiErr)
		require.NotSame(t, adaptor.httpPayload, resp)
		require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
		require.Zero(t, adaptor.httpCalls)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Contains(t, string(body), `"response.completed"`)
		require.NoError(t, resp.Body.Close())
		turn.Upstream.Close()
	}
}
