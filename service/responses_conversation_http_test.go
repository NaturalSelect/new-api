package service

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	responsesAssistantItem = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`
	responsesReplayedItems = `{"type":"message","role":"user","content":"hello"},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`
)

func newResponsesTestInfo(channelID int, key string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channelID, ApiKey: key}}
}

func newResponsesHTTPContext(userID int, body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(constant.ContextKeyUserId), userID)
	return c
}

func responsesRequestBody(t *testing.T, c *gin.Context) string {
	t.Helper()
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	return string(body)
}

// playResponsesTurn runs one turn on a channel and reports the upstream body it would send.
func playResponsesTurn(t *testing.T, userID int, body string, info *relaycommon.RelayInfo, upstreamKeepsResponses bool, responseID string) (upstreamBody []byte, incremental bool) {
	t.Helper()
	full, turn := BeginResponsesConversationTurn(userID, []byte(body))
	require.True(t, turn.known)
	turn.BeginAttempt(info, upstreamKeepsResponses)
	upstreamBody, incremental, err := turn.ShapeUpstreamBody(full)
	require.NoError(t, err)
	completeResponsesConversationTurn(t, turn, responseID, responsesAssistantItem)
	_, ok := turn.Commit()
	require.True(t, ok)
	return upstreamBody, incremental
}

func continueResponsesBody(previous string, extra string) string {
	return `{"model":"m",` + extra + `"previous_response_id":"` + previous + `","input":[{"type":"message","role":"user","content":"again"}]}`
}

func TestBeginResponsesHTTPConversationTurnExpandsCachedHistory(t *testing.T) {
	const userID = 9310
	first := newResponsesHTTPContext(userID, `{"model":"m","input":"hello"}`)
	firstTurn, apiErr := BeginResponsesHTTPConversationTurn(first)
	require.Nil(t, apiErr)
	require.NotNil(t, firstTurn)
	require.Same(t, firstTurn, ResponsesConversationTurnFrom(first))
	require.JSONEq(t, `{"model":"m","input":"hello"}`, responsesRequestBody(t, first))
	completeResponsesConversationTurn(t, firstTurn, "resp_h1", responsesAssistantItem)
	_, ok := firstTurn.Commit()
	require.True(t, ok)

	second := newResponsesHTTPContext(userID, `{"model":"m","previous_response_id":"resp_h1","input":"again"}`)
	secondTurn, apiErr := BeginResponsesHTTPConversationTurn(second)

	require.Nil(t, apiErr)
	require.Same(t, secondTurn, ResponsesConversationTurnFrom(second))
	body := responsesRequestBody(t, second)
	require.False(t, gjson.Get(body, "previous_response_id").Exists())
	require.JSONEq(t, `[`+responsesReplayedItems+`,{"type":"message","role":"user","content":"again"}]`, gjson.Get(body, "input").Raw)
	require.Equal(t, int64(len(body)), second.Request.ContentLength)
}

func TestBeginResponsesHTTPConversationTurnLeavesOtherRequestsAlone(t *testing.T) {
	const userID = 9311
	socketTurnContext := newResponsesHTTPContext(userID, `{"input":"x"}`)
	socketTurnContext.Request = socketTurnContext.Request.WithContext(
		relaycommon.AttachResponsesSocketTurn(socketTurnContext.Request.Context(), &relaycommon.ResponsesSocketTurn{}))

	for name, c := range map[string]*gin.Context{
		"the client asked not to store the response": newResponsesHTTPContext(userID, `{"store":false,"input":"x"}`),
		"a background response":                      newResponsesHTTPContext(userID, `{"background":true,"input":"x"}`),
		"a conversation object":                      newResponsesHTTPContext(userID, `{"conversation":"conv_1","input":"x"}`),
		"a previous response the gateway lost":       newResponsesHTTPContext(userID, `{"previous_response_id":"resp_lost","input":"x"}`),
		"an input that cannot be cached":             newResponsesHTTPContext(userID, `{"input":{"a":1}}`),
		"a turn of a socket session":                 socketTurnContext,
		"a body larger than one cached conversation": newResponsesHTTPContext(userID, `{"input":"`+strings.Repeat("x", responsesConversationMaxBytes)+`"}`),
	} {
		t.Run(name, func(t *testing.T) {
			before := responsesRequestBody(t, c)
			turn, apiErr := BeginResponsesHTTPConversationTurn(c)
			require.Nil(t, turn)
			require.Nil(t, apiErr)
			require.Nil(t, ResponsesConversationTurnFrom(c))
			require.Equal(t, before, responsesRequestBody(t, c))
		})
	}
}

func TestResponsesConversationShapeUpstreamBody(t *testing.T) {
	const userID = 9312
	channelA := newResponsesTestInfo(1, "sk-a")
	fullInput := `[` + responsesReplayedItems + `,{"type":"message","role":"user","content":"again"}]`
	var seeded int
	seed := func(info *relaycommon.RelayInfo, upstreamKeepsResponses bool) string {
		seeded++
		responseID := "resp_shape_" + strconv.Itoa(seeded)
		playResponsesTurn(t, userID, `{"model":"m","input":"hello"}`, info, upstreamKeepsResponses, responseID)
		return responseID
	}

	for _, tc := range []struct {
		name            string
		seededOn        *relaycommon.RelayInfo
		seededKept      bool
		attempt         *relaycommon.RelayInfo
		attemptKeeps    bool
		bodyExtra       string
		wantIncremental bool
	}{
		{name: "the channel that holds the response gets only the new input", seededOn: channelA, seededKept: true, attempt: channelA, attemptKeeps: true, wantIncremental: true},
		{name: "a channel that does not keep responses gets the full input", seededOn: channelA, seededKept: true, attempt: channelA},
		{name: "another channel gets the full input", seededOn: channelA, seededKept: true, attempt: newResponsesTestInfo(2, "sk-a"), attemptKeeps: true},
		{name: "another key of the same channel gets the full input", seededOn: channelA, seededKept: true, attempt: newResponsesTestInfo(1, "sk-b"), attemptKeeps: true},
		{name: "a response nobody kept upstream gets the full input", seededOn: channelA, attempt: channelA, attemptKeeps: true},
		{name: "a body that asks the upstream not to store gets the full input", seededOn: channelA, seededKept: true, attempt: channelA, attemptKeeps: true, bodyExtra: `"store":false,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := seed(tc.seededOn, tc.seededKept)
			full, turn := BeginResponsesConversationTurn(userID, []byte(continueResponsesBody(previous, tc.bodyExtra)))
			turn.BeginAttempt(tc.attempt, tc.attemptKeeps)

			body, incremental, err := turn.ShapeUpstreamBody(full)

			require.NoError(t, err)
			require.Equal(t, tc.wantIncremental, incremental)
			if tc.wantIncremental {
				require.Equal(t, previous, gjson.GetBytes(body, "previous_response_id").String())
				require.JSONEq(t, `[{"type":"message","role":"user","content":"again"}]`, gjson.GetBytes(body, "input").Raw)
				require.Equal(t, "m", gjson.GetBytes(body, "model").String())
				return
			}
			require.Equal(t, full, body)
			require.False(t, gjson.GetBytes(body, "previous_response_id").Exists())
			require.JSONEq(t, fullInput, gjson.GetBytes(body, "input").Raw)
		})
	}

	t.Run("a continuation without new input gets the full input", func(t *testing.T) {
		previous := seed(channelA, true)
		full, turn := BeginResponsesConversationTurn(userID, []byte(`{"model":"m","previous_response_id":"`+previous+`"}`))
		turn.BeginAttempt(channelA, true)

		body, incremental, err := turn.ShapeUpstreamBody(full)

		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, full, body)
	})

	t.Run("a first turn and a nil turn send the body as it is", func(t *testing.T) {
		full, first := BeginResponsesConversationTurn(userID, []byte(`{"input":"hello"}`))
		first.BeginAttempt(channelA, true)
		body, incremental, err := first.ShapeUpstreamBody(full)
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, full, body)

		var none *ResponsesConversationTurn
		none.BeginAttempt(channelA, true)
		body, incremental, err = none.ShapeUpstreamBody(full)
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, full, body)
	})
}

func TestResponsesConversationHolderFollowsTheLastTurn(t *testing.T) {
	const userID = 9313
	channelA := newResponsesTestInfo(1, "sk-a")
	channelB := newResponsesTestInfo(2, "sk-b")
	var previous string
	var turns int
	play := func(info *relaycommon.RelayInfo, upstreamKeepsResponses bool, extra string) (incremental bool) {
		turns++
		responseID := "resp_follow_" + strconv.Itoa(turns)
		body := `{"model":"m","input":"hello"}`
		if previous != "" {
			body = continueResponsesBody(previous, extra)
		}
		_, incremental = playResponsesTurn(t, userID, body, info, upstreamKeepsResponses, responseID)
		previous = responseID
		return incremental
	}

	require.False(t, play(channelA, true, ""), "a first turn has nothing to continue")
	require.True(t, play(channelA, true, ""), "the channel that served the last turn holds the response")
	require.False(t, play(channelB, true, ""), "another channel has to be given the full input")
	require.True(t, play(channelB, true, ""))
	require.False(t, play(channelB, false, ""))
	require.False(t, play(channelB, true, ""), "a turn the upstream did not keep leaves no holder")
	require.True(t, play(channelB, true, ""))
	require.False(t, play(channelB, true, `"store":false,`))
	require.False(t, play(channelB, true, ""), "a turn sent with store false leaves no holder")
	require.True(t, play(channelB, true, ""))
}

func TestResponsesConversationRecoverRejectedContinue(t *testing.T) {
	const userID = 9314
	channelA := newResponsesTestInfo(1, "sk-a")
	seed := func(responseID string) (full []byte, turn *ResponsesConversationTurn) {
		playResponsesTurn(t, userID, `{"model":"m","input":"hello"}`, channelA, true, responseID)
		full, turn = BeginResponsesConversationTurn(userID, []byte(continueResponsesBody(responseID, "")))
		turn.BeginAttempt(channelA, true)
		return full, turn
	}

	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		t.Run("status "+strconv.Itoa(status)+" is resent in full", func(t *testing.T) {
			full, turn := seed("resp_recover_" + strconv.Itoa(status))
			_, incremental, err := turn.ShapeUpstreamBody(full)
			require.NoError(t, err)
			require.True(t, incremental)

			resend, apiErr := turn.RecoverRejectedContinue(status)
			require.True(t, resend)
			require.Nil(t, apiErr)

			body, incremental, err := turn.ShapeUpstreamBody(full)
			require.NoError(t, err)
			require.False(t, incremental)
			require.Equal(t, full, body)
		})
	}

	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run("status "+strconv.Itoa(status)+" is left to the normal error path", func(t *testing.T) {
			full, turn := seed("resp_recover_" + strconv.Itoa(status))

			resend, apiErr := turn.RecoverRejectedContinue(status)
			require.False(t, resend)
			require.Nil(t, apiErr)

			_, incremental, err := turn.ShapeUpstreamBody(full)
			require.NoError(t, err)
			require.True(t, incremental, "the holder stays so a retry can still continue upstream")
		})
	}

	t.Run("a nil turn recovers nothing", func(t *testing.T) {
		var none *ResponsesConversationTurn
		resend, apiErr := none.RecoverRejectedContinue(http.StatusBadRequest)
		require.False(t, resend)
		require.Nil(t, apiErr)
	})
}

func TestResponsesConversationObservesAReplyThatWasNotStreamed(t *testing.T) {
	const userID = 9315
	_, first := BeginResponsesConversationTurn(userID, []byte(`{"input":"hello"}`))
	first.Observe([]byte(`{"id":"resp_plain_1","object":"response","status":"completed","output":[` +
		responsesAssistantItem + `,{"id":"rs_1","type":"reasoning","summary":[]}]}`))
	responseID, ok := first.Commit()
	require.True(t, ok)
	require.Equal(t, "resp_plain_1", responseID)

	replay, _ := BeginResponsesConversationTurn(userID, []byte(continueResponsesBody("resp_plain_1", "")))

	require.JSONEq(t, `[`+responsesReplayedItems+`,{"id":"rs_1","type":"reasoning","summary":[]},{"type":"message","role":"user","content":"again"}]`, gjson.GetBytes(replay, "input").Raw)
}

func TestResponsesConversationIgnoresRepliesThatAreNotCompleted(t *testing.T) {
	for name, reply := range map[string]string{
		"incomplete":       `{"id":"resp_x","object":"response","status":"incomplete","output":[]}`,
		"failed":           `{"id":"resp_x","object":"response","status":"failed","output":[]}`,
		"without an id":    `{"object":"response","status":"completed","output":[]}`,
		"not a response":   `{"id":"resp_x","object":"list","status":"completed"}`,
		"a stream event":   `{"type":"response.created","id":"resp_x","object":"response","status":"completed"}`,
		"an error body":    `{"error":{"message":"boom"}}`,
		"not a JSON value": `data`,
	} {
		t.Run(name, func(t *testing.T) {
			_, turn := BeginResponsesConversationTurn(9316, []byte(`{"input":"hello"}`))
			turn.Observe([]byte(reply))
			_, ok := turn.Commit()
			require.False(t, ok)
		})
	}
}
