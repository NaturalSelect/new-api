package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	responsesFirstBody     = `{"model":"gpt","input":"hello"}`
	responsesContinueBody  = `{"model":"gpt","previous_response_id":"resp_h1","input":[{"type":"message","role":"user","content":"again"}]}`
	responsesCompletedBody = `{"id":"resp_h1","object":"response","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`
)

// responsesUpstream answers every request with the next scripted status and an error body.
type responsesUpstream struct {
	mu       sync.Mutex
	statuses []int
	bodies   []string
}

func (u *responsesUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	defer u.mu.Unlock()
	status := u.statuses[min(len(u.bodies), len(u.statuses)-1)]
	u.bodies = append(u.bodies, string(body))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"refused"}}`))
}

func startResponsesUpstream(t *testing.T, statuses ...int) (*responsesUpstream, string) {
	t.Helper()
	upstream := &responsesUpstream{statuses: statuses}
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	return upstream, server.URL
}

func newResponsesRequest(userID int, body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(constant.ContextKeyUserId), userID)
	return c
}

// completeResponseOnChannel answers a first turn as if the channel had served it, so it becomes the holder of response resp_h1.
func completeResponseOnChannel(t *testing.T, userID int, channelID int, key string) {
	t.Helper()
	_, turn := beginResponsesReply(t, userID, responsesFirstBody)
	turn.BeginAttempt(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channelID, ApiKey: key}}, true)
	turn.Observe([]byte(responsesCompletedBody))
	_, committed := turn.Commit()
	require.True(t, committed)
}

// runResponsesHelper sends a Responses request through ResponsesHelper to the OpenAI channel 12 served by upstreamURL.
func runResponsesHelper(t *testing.T, userID int, upstreamURL string, channelSwitchOn bool, body string) *types.NewAPIError {
	t.Helper()
	return runResponsesHelperOnChannelType(t, userID, constant.ChannelTypeOpenAI, upstreamURL, channelSwitchOn, body)
}

func runResponsesHelperOnChannelType(t *testing.T, userID int, channelType int, upstreamURL string, channelSwitchOn bool, body string) *types.NewAPIError {
	t.Helper()
	_, apiErr := runResponsesHelperForInfo(t, userID, channelType, upstreamURL, channelSwitchOn, body)
	return apiErr
}

func runResponsesHelperForInfo(t *testing.T, userID int, channelType int, upstreamURL string, channelSwitchOn bool, body string) (*relaycommon.RelayInfo, *types.NewAPIError) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	c := newResponsesRequest(userID, body)
	_, apiErr := service.BeginResponsesHTTPConversationTurn(c)
	require.Nil(t, apiErr)
	common.SetContextKey(c, constant.ContextKeyChannelType, channelType)
	common.SetContextKey(c, constant.ContextKeyChannelId, 12)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstreamURL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-a")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{ResponsesPreviousResponseEnabled: channelSwitchOn})

	request, err := helper.GetAndValidateRequest(c, types.RelayFormatOpenAIResponses)
	require.NoError(t, err)
	info := relaycommon.GenRelayInfoResponses(c, request.(*dto.OpenAIResponsesRequest))
	return info, ResponsesHelper(c, info)
}

func TestResponsesCompactRequiresChannelOptIn(t *testing.T) {
	service.InitHttpClient()
	upstream, url := startResponsesUpstream(t, http.StatusBadRequest)
	c := newResponsesRequest(1, responsesFirstBody)
	c.Request.URL.Path = "/v1/responses/compact"
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, url)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-openai-compact")
	info := relaycommon.GenRelayInfoResponsesCompaction(c, &dto.OpenAIResponsesCompactionRequest{Model: "gpt"})
	apiErr := ResponsesHelper(c, info)
	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodeResponsesCompactDisabled, apiErr.GetErrorCode())
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	require.True(t, types.IsSkipRetryError(apiErr))
	require.False(t, types.IsChannelError(apiErr))
	require.Empty(t, upstream.bodies)

	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{ResponsesCompactEnabled: true})
	apiErr = ResponsesHelper(c, info)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Len(t, upstream.bodies, 1)
	require.Equal(t, "gpt", gjson.Get(upstream.bodies[0], "model").String())
}

func TestResponsesHelperSendsOnlyNewInputToTheChannelHoldingTheResponse(t *testing.T) {
	const userID = 7461
	completeResponseOnChannel(t, userID, 12, "sk-a")
	upstream, upstreamURL := startResponsesUpstream(t, http.StatusNotFound, http.StatusBadRequest)

	apiErr := runResponsesHelper(t, userID, upstreamURL, true, responsesContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.bodies, 2, "the refused incremental request is resent once")

	incremental := upstream.bodies[0]
	require.Equal(t, "resp_h1", gjson.Get(incremental, "previous_response_id").String())
	require.JSONEq(t, `[{"type":"message","role":"user","content":"again"}]`, gjson.Get(incremental, "input").Raw)
	require.Equal(t, "gpt", gjson.Get(incremental, "model").String())

	full := upstream.bodies[1]
	require.False(t, gjson.Get(full, "previous_response_id").Exists())
	require.Len(t, gjson.Get(full, "input").Array(), 3)
}

func TestResponsesHelperSendsFullInputToAChannelWithoutTheSwitch(t *testing.T) {
	const userID = 7462
	completeResponseOnChannel(t, userID, 12, "sk-a")
	upstream, upstreamURL := startResponsesUpstream(t, http.StatusBadRequest)

	apiErr := runResponsesHelper(t, userID, upstreamURL, false, responsesContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.bodies, 1)
	require.False(t, gjson.Get(upstream.bodies[0], "previous_response_id").Exists())
	require.Len(t, gjson.Get(upstream.bodies[0], "input").Array(), 3)
}

func TestResponsesHelperSendsFullInputToAChannelThatDoesNotHoldTheResponse(t *testing.T) {
	const userID = 7463
	completeResponseOnChannel(t, userID, 99, "sk-z")
	upstream, upstreamURL := startResponsesUpstream(t, http.StatusBadRequest)

	apiErr := runResponsesHelper(t, userID, upstreamURL, true, responsesContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.bodies, 1)
	require.False(t, gjson.Get(upstream.bodies[0], "previous_response_id").Exists())
	require.Len(t, gjson.Get(upstream.bodies[0], "input").Array(), 3)
}

func TestResponsesHelperPassesAPreviousResponseTheGatewayLostThrough(t *testing.T) {
	upstream, upstreamURL := startResponsesUpstream(t, http.StatusNotFound)

	apiErr := runResponsesHelper(t, 7464, upstreamURL, true, responsesContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.bodies, 1, "the gateway has no conversation to resend")
	require.Equal(t, "resp_h1", gjson.Get(upstream.bodies[0], "previous_response_id").String())
	require.Len(t, gjson.Get(upstream.bodies[0], "input").Array(), 1)
}

func TestResponsesHelperLeavesAFirstTurnAlone(t *testing.T) {
	upstream, upstreamURL := startResponsesUpstream(t, http.StatusBadRequest)

	apiErr := runResponsesHelper(t, 7465, upstreamURL, true, responsesFirstBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.bodies, 1)
	require.Equal(t, "hello", gjson.Get(upstream.bodies[0], "input").String())
	require.False(t, gjson.Get(upstream.bodies[0], "previous_response_id").Exists())
}

func TestResponsesHelperAnswersALostPreviousResponseLikeOpenAIOnChannelsThatCannotContinueIt(t *testing.T) {
	channelTypes := map[string]int{"claude": constant.ChannelTypeAnthropic, "gemini": constant.ChannelTypeGemini}
	for name, channelType := range channelTypes {
		t.Run(name, func(t *testing.T) {
			upstream, upstreamURL := startResponsesUpstream(t, http.StatusOK)

			apiErr := runResponsesHelperOnChannelType(t, 7466, channelType, upstreamURL, false, responsesContinueBody)

			require.NotNil(t, apiErr)
			require.Empty(t, upstream.bodies, "the request is refused before it reaches the upstream")
			require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			require.True(t, types.IsSkipRetryError(apiErr))
			openAIError := apiErr.ToOpenAIError()
			require.Equal(t, "previous_response_not_found", openAIError.Code)
			require.Equal(t, "invalid_request_error", openAIError.Type)
			require.Equal(t, "previous_response_id", openAIError.Param)
		})
	}
}

func TestResponsesHelperRecordsHowAContinuationWentUpstream(t *testing.T) {
	tests := []struct {
		name       string
		userID     int
		holder     bool
		switchOn   bool
		body       string
		statuses   []int
		continuing string
	}{
		{"only the new input went to the holder", 7470, true, true, responsesContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationIncremental},
		{"the full input was resent after the holder refused", 7471, true, true, responsesContinueBody, []int{http.StatusNotFound, http.StatusTooManyRequests}, relaycommon.UpstreamContinuationFull},
		{"a channel without the switch got the full input", 7472, true, false, responsesContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationFull},
		{"a response the gateway lost went upstream as it was", 7473, false, true, responsesContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationIncremental},
		{"a first turn continues nothing", 7474, false, true, responsesFirstBody, []int{http.StatusTooManyRequests}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.holder {
				completeResponseOnChannel(t, tc.userID, 12, "sk-a")
			}
			_, upstreamURL := startResponsesUpstream(t, tc.statuses...)

			info, apiErr := runResponsesHelperForInfo(t, tc.userID, constant.ChannelTypeOpenAI, upstreamURL, tc.switchOn, tc.body)

			require.NotNil(t, apiErr)
			require.Equal(t, tc.continuing, info.UpstreamContinuation)
			require.False(t, info.UpstreamWebSocket)
		})
	}
}

func TestResponsesHelperRecordsAContinuationExpandedForAChannelThatCannotContinueIt(t *testing.T) {
	const userID = 7475
	completeResponseOnChannel(t, userID, 12, "sk-a")
	_, upstreamURL := startResponsesUpstream(t, http.StatusTooManyRequests)

	info, apiErr := runResponsesHelperForInfo(t, userID, constant.ChannelTypeGemini, upstreamURL, false, responsesContinueBody)

	require.NotNil(t, apiErr)
	require.Equal(t, relaycommon.UpstreamContinuationFull, info.UpstreamContinuation)
}
