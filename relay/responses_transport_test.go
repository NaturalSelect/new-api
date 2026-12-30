package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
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

func TestNewAPIErrorFromRequestConversion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		code   types.ErrorCode
		status int
	}{
		{"unsupported media", types.ErrUnsupportedMedia, types.ErrorCodeInvalidRequest, http.StatusBadRequest},
		{"wrapped media", fmt.Errorf("input[0]: %w", types.ErrUnsupportedMedia), types.ErrorCodeInvalidRequest, http.StatusBadRequest},
		{"same text only", errors.New(types.ErrUnsupportedMedia.Error()), types.ErrorCodeConvertRequestFailed, http.StatusInternalServerError},
		{"existing API error", types.NewErrorWithStatusCode(errors.New("denied"), types.ErrorCodeAccessDenied, http.StatusForbidden), types.ErrorCodeAccessDenied, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apiErr := newAPIErrorFromRequestConversion(tc.err)
			require.ErrorIs(t, apiErr, tc.err)
			require.Equal(t, tc.code, apiErr.GetErrorCode())
			require.Equal(t, tc.status, apiErr.StatusCode)
			require.True(t, types.IsSkipRetryError(apiErr))
			require.False(t, types.IsChannelError(apiErr))
		})
	}
}

type unsupportedMediaAdaptor struct {
	fakeTransportAdaptor
}

func (*unsupportedMediaAdaptor) ConvertOpenAIResponsesRequest(*gin.Context, *relaycommon.RelayInfo, dto.OpenAIResponsesRequest) (any, error) {
	return nil, fmt.Errorf("input[0]: %w", types.ErrUnsupportedMedia)
}

func TestChatViaResponsesRejectsUnsupportedMediaBeforeSending(t *testing.T) {
	info := newTransportTestInfo(appconstant.APITypeOpenAI)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	info.RequestURLPath = "/v1/chat/completions"
	adaptor := &unsupportedMediaAdaptor{}
	req := &dto.GeneralOpenAIRequest{Model: "gpt-4o", Messages: []dto.Message{{Role: "user", Content: "hi"}}}

	usage, apiErr := chatCompletionsViaResponses(newTransportTestContext(nil), info, adaptor, req)

	require.Nil(t, usage)
	require.ErrorIs(t, apiErr, types.ErrUnsupportedMedia)
	require.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.True(t, types.IsSkipRetryError(apiErr))
	require.Zero(t, adaptor.httpCalls)
	require.Equal(t, relayconstant.RelayModeChatCompletions, info.RelayMode)
	require.Equal(t, "/v1/chat/completions", info.RequestURLPath)
}

func TestChatViaResponsesRejectsIncompatibleSecondContentPart(t *testing.T) {
	info := newTransportTestInfo(appconstant.APITypeOpenAI)
	info.ChannelType = appconstant.ChannelTypeOpenAI
	info.RelayMode = relayconstant.RelayModeChatCompletions
	adaptor := &fakeTransportAdaptor{Adaptor: GetAdaptor(info.ApiType)}
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"gpt-4o","messages":[{"role":"user","content":[
		{"type":"text","text":"look at this"},
		{"type":"video_url","video_url":{"url":"https://example.com/private-video.mp4"}}
	]}]}`, &request))

	usage, apiErr := chatCompletionsViaResponses(newTransportTestContext(nil), info, adaptor, &request)

	require.Nil(t, usage)
	require.ErrorIs(t, apiErr, types.ErrUnsupportedMedia)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.True(t, types.IsSkipRetryError(apiErr))
	require.ErrorContains(t, apiErr, "messages[0].content[1]")
	require.NotContains(t, apiErr.Error(), "private-video.mp4")
	require.Zero(t, adaptor.httpCalls)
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
		{true, map[string]any{"service_tier": "auto"}, "auto"},
		{true, map[string]any{"operations": []any{map[string]any{"mode": "delete", "path": "service_tier"}}}, ""},
	} {
		info := newTransportTestInfo(appconstant.APITypeOpenAI)
		info.ChannelType = appconstant.ChannelTypeOpenAI
		info.ChannelOtherSettings.AllowServiceTier = tc.allowed
		info.ParamOverride = tc.override
		info.IsStream = false
		adaptor := &fakeTransportAdaptor{
			Adaptor:     GetAdaptor(info.ApiType),
			httpPayload: &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"service_tier":"priority","output":[],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`))},
		}
		req := &dto.GeneralOpenAIRequest{Model: "gpt-5.4", ServiceTier: []byte(`"priority"`), Messages: []dto.Message{{Role: "user", Content: "hi"}}}
		_, apiErr := chatCompletionsViaResponses(newTransportTestContext(nil), info, adaptor, req)
		require.Nil(t, apiErr)
		require.Equal(t, 1, adaptor.httpCalls)
		require.Equal(t, tc.want, info.UpstreamServiceTier)
	}
}

func TestRealtimeServiceTierHandshakeAndRetry(t *testing.T) {
	c := newTransportTestContext(nil)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime?model=local&service_tier=Fast&x=0", nil)
	common.SetContextKey(c, appconstant.ContextKeyChannelType, appconstant.ChannelTypeOpenAI)
	common.SetContextKey(c, appconstant.ContextKeyOriginalModel, "local")
	c.Set("model_mapping", `{"local":"upstream"}`)
	info := relaycommon.GenRelayInfoWs(c, nil)
	frozen := info.ServiceTierRates
	for _, allowed := range []bool{true, false} {
		common.SetContextKey(c, appconstant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AllowServiceTier: allowed})
		require.NoError(t, prepareRealtimeRequest(c, info))
		require.Same(t, frozen, info.ServiceTierRates)
		require.Equal(t, "upstream", info.UpstreamModelName)
		require.Contains(t, info.RequestURLPath, "model=upstream")
		require.Contains(t, info.RequestURLPath, "x=0")
		require.Equal(t, allowed, strings.Contains(info.RequestURLPath, "service_tier=Fast"))
		require.Equal(t, allowed, info.UpstreamServiceTier == "fast")
		info.RecordOpenAIServiceTier("premium")
	}
	require.Empty(t, info.UpstreamSpeed)
	require.Equal(t, "local", c.Query("model"))
	require.Equal(t, "Fast", c.Query("service_tier"))
}

func TestResponsesSocketRequestServiceTierLog(t *testing.T) {
	oldTimeout := appconstant.StreamingTimeout
	appconstant.StreamingTimeout = 30
	t.Cleanup(func() { appconstant.StreamingTimeout = oldTimeout })
	for _, tc := range []struct {
		name    string
		channel int
		allow   bool
		final   string
	}{
		{"missing final tier", appconstant.ChannelTypeOpenAI, true, ""},
		{"upstream downgrade", appconstant.ChannelTypeOpenAI, true, "default"},
		{"codex downgrade", appconstant.ChannelTypeCodex, true, "default"},
		{"filtered tier", appconstant.ChannelTypeCodex, false, "priority"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const frame = `{"type":"response.create","model":"gpt-6.3-astra","input":"hi","service_tier":"priority"}`
			turn, body, err := relaycommon.ParseResponsesSocketCreate([]byte(frame), relaycommon.NewResponsesUpstreamSocket())
			require.NoError(t, err)
			defer turn.Upstream.Close()
			c := newTransportTestContext(turn)
			apiType, _ := common.ChannelType2APIType(tc.channel)
			info := newTransportTestInfo(apiType)
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal(body, &req))
			info.Request = &req
			info.RelayFormat = types.RelayFormatOpenAIResponses
			info.ChannelType = tc.channel
			info.UpstreamModelName = req.Model
			info.ChannelOtherSettings.AllowServiceTier = tc.allow
			body, err = relaycommon.RemoveDisabledFields(body, info.ChannelOtherSettings, false)
			require.NoError(t, err)
			info.CaptureUpstreamPricingTier(body)
			sent := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				_, data, err := conn.ReadMessage()
				var upstream dto.OpenAIResponsesRequest
				if err != nil || common.Unmarshal(data, &upstream) != nil {
					return
				}
				sent <- upstream.ServiceTier
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"service_tier":"auto"}}`))
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.in_progress","response":{"service_tier":"auto"}}`))
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"resp_log","service_tier":"`+tc.final+`","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`))
			}))
			defer server.Close()
			adaptor := &fakeTransportAdaptor{Adaptor: GetAdaptor(info.ApiType), url: server.URL}
			resp, apiErr := sendResponsesRequest(c, info, adaptor, strings.NewReader(string(body)))
			require.Nil(t, apiErr)
			require.NotNil(t, resp)
			_, apiErr = adaptor.DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			require.Len(t, sent, 1)
			other := service.GenerateTextOtherInfo(c, info, 1, 1, 1, 0, 0, 0, -1)
			require.Equal(t, "client_and_upstream", other["responses_ws"])
			require.Equal(t, "priority", other["requested_service_tier"])
			if tc.allow {
				require.Equal(t, "priority", <-sent)
				require.Equal(t, "priority", other["service_tier"])
				require.Equal(t, 2.0, other["service_tier_ratio"])
				require.Equal(t, 2.0, info.TokenPriceMultiplier())
			} else {
				require.Empty(t, <-sent)
				require.NotContains(t, other, "service_tier")
				require.NotContains(t, other, "service_tier_ratio")
				require.Equal(t, 1.0, info.TokenPriceMultiplier())
			}
		})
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
