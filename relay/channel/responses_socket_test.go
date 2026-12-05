package channel

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	common2 "github.com/QuantumNous/new-api/common"
	constant2 "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type fakeResponsesSocketAdaptor struct {
	Adaptor
	url           string
	handshakeFlag bool
}

func (a *fakeResponsesSocketAdaptor) GetRequestURL(*relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}

func (a *fakeResponsesSocketAdaptor) SetupRequestHeader(_ *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	a.handshakeFlag = info.UpstreamSocketHandshake
	req.Set("Authorization", "Bearer upstream-key")
	req.Set("Accept", "text/event-stream")
	req.Set("Content-Type", "application/json")
	return nil
}

// fakeResponsesSocketUpstream answers every received frame with the scripted events, or with replyFor's events when set.
type fakeResponsesSocketUpstream struct {
	server   *httptest.Server
	mu       sync.Mutex
	accepted int
	received [][]byte
	headers  []http.Header
	reply    [][]byte
	replyFor func(frame []byte) []string
}

func newFakeResponsesSocketUpstream(t *testing.T, reply ...string) *fakeResponsesSocketUpstream {
	t.Helper()
	upstream := &fakeResponsesSocketUpstream{}
	for _, event := range reply {
		upstream.reply = append(upstream.reply, []byte(event))
	}
	upgrader := websocket.Upgrader{}
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		upstream.mu.Lock()
		upstream.accepted++
		upstream.headers = append(upstream.headers, r.Header.Clone())
		upstream.mu.Unlock()
		for {
			_, frame, err := conn.ReadMessage()
			if err != nil {
				return
			}
			upstream.mu.Lock()
			upstream.received = append(upstream.received, frame)
			reply := upstream.reply
			replyFor := upstream.replyFor
			upstream.mu.Unlock()
			if replyFor != nil {
				reply = nil
				for _, event := range replyFor(frame) {
					reply = append(reply, []byte(event))
				}
			}
			for _, event := range reply {
				if err := conn.WriteMessage(websocket.TextMessage, event); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(upstream.server.Close)
	return upstream
}

func (u *fakeResponsesSocketUpstream) setReplyFor(replyFor func(frame []byte) []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.replyFor = replyFor
}

func (u *fakeResponsesSocketUpstream) url() string {
	return u.server.URL
}

func (u *fakeResponsesSocketUpstream) snapshot() (accepted int, received [][]byte, headers []http.Header) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.accepted, append([][]byte(nil), u.received...), append([]http.Header(nil), u.headers...)
}

func newResponsesSocketTestContext(t *testing.T) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(context.Background())
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 7, ApiKey: "sk-test"},
		IsStream:    true,
	}
	return c, info
}

func readSSEDataLines(t *testing.T, body io.Reader) []string {
	t.Helper()
	var lines []string
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		if payload, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
			lines = append(lines, payload)
		}
	}
	require.NoError(t, scanner.Err())
	return lines
}

func TestDoResponsesSocketRequestStreamsEventsAndReusesConnection(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t,
		`{"type":"response.created"}`,
		`{"type":"response.output_text.delta","delta":"hi"}`,
		`{"type":"response.completed","response":{"usage":{"input_tokens":1}}}`,
	)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{StreamID: "lane-1", Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	for round := 0; round < 2; round++ {
		c, info := newResponsesSocketTestContext(t)
		resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5","input":"hi","stream":true}`))
		require.NoError(t, err)
		require.True(t, served)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

		lines := readSSEDataLines(t, resp.Body)
		require.Len(t, lines, 3)
		require.Equal(t, "response.created", gjson.Get(lines[0], "type").String())
		require.Equal(t, "response.completed", gjson.Get(lines[2], "type").String())
		require.NoError(t, resp.Body.Close())
		require.False(t, info.UpstreamSocketHandshake)
	}

	accepted, received, headers := upstream.snapshot()
	require.Equal(t, 1, accepted, "the second turn must reuse the upstream connection")
	require.Len(t, received, 2)
	require.Equal(t, "response.create", gjson.GetBytes(received[0], "type").String())
	require.Equal(t, "lane-1", gjson.GetBytes(received[0], "stream_id").String())
	require.False(t, gjson.GetBytes(received[0], "stream").Exists())
	require.Equal(t, "Bearer upstream-key", headers[0].Get("Authorization"))
	require.Empty(t, headers[0].Get("Accept"))
	require.True(t, adaptor.handshakeFlag, "headers of the handshake must be built with the handshake flag set")
}

func TestDoResponsesSocketRequestTurnsFirstErrorEventIntoErrorResponse(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t, `{"type":"error","status":429,"error":{"type":"rate_limit_error","message":"slow down"}}`)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	c, info := newResponsesSocketTestContext(t)
	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5"}`))
	require.NoError(t, err)
	require.True(t, served)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "slow down", gjson.GetBytes(body, "error.message").String())

	_, pinned := turn.Upstream.GetPinnedChannelID()
	require.True(t, pinned, "a request-level error leaves the connection usable")
}

func TestDoResponsesSocketRequestFallsBackWhenDialFails(t *testing.T) {
	plainHTTP := httptest.NewServer(http.NotFoundHandler())
	defer plainHTTP.Close()

	adaptor := &fakeResponsesSocketAdaptor{url: plainHTTP.URL}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	body := strings.NewReader(`{"model":"gpt-5"}`)
	c, info := newResponsesSocketTestContext(t)
	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, body)
	require.NoError(t, err)
	require.False(t, served)
	require.Nil(t, resp)
	require.Equal(t, int64(len(`{"model":"gpt-5"}`)), int64(body.Len()), "the request body must stay unread for the HTTP fallback")

	_, _, err = turn.Upstream.Acquire(info.ChannelId, info.ApiKey, nil)
	require.ErrorIs(t, err, relaycommon.ErrResponsesUpstreamSocketUnavailable)
}

func TestDoResponsesSocketRequestDiscardsConnectionOnEarlyClose(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t,
		`{"type":"response.created"}`,
		`{"type":"response.completed"}`,
	)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	c, info := newResponsesSocketTestContext(t)
	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5"}`))
	require.NoError(t, err)
	require.True(t, served)
	require.NoError(t, resp.Body.Close())

	_, pinned := turn.Upstream.GetPinnedChannelID()
	require.False(t, pinned, "a turn abandoned before its terminal event leaves frames behind, so the connection is dropped")
}

func runResponsesSocketTurn(t *testing.T, adaptor *fakeResponsesSocketAdaptor, turn *relaycommon.ResponsesSocketTurn, channelID int, body string) []string {
	t.Helper()
	lines, _ := runResponsesSocketTurnForInfo(t, adaptor, turn, channelID, body)
	return lines
}

func runResponsesSocketTurnForInfo(t *testing.T, adaptor *fakeResponsesSocketAdaptor, turn *relaycommon.ResponsesSocketTurn, channelID int, body string) ([]string, *relaycommon.RelayInfo) {
	t.Helper()
	c, info := newResponsesSocketTestContext(t)
	info.ChannelId = channelID
	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(body))
	require.NoError(t, err)
	require.True(t, served)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	lines := readSSEDataLines(t, resp.Body)
	require.NoError(t, resp.Body.Close())
	return lines, info
}

const (
	firstTurnBody  = `{"model":"gpt-5","input":[{"role":"user","content":"one"}],"stream":true}`
	secondTurnBody = `{"model":"gpt-5","input":[{"role":"user","content":"one"},{"role":"assistant","content":"two"},{"role":"user","content":"three"}],"stream":true}`
	secondTurnNew  = `[{"role":"user","content":"three"}]`
)

func TestDoResponsesSocketRequestSendsIncrementalFrameWhenConnectionHoldsPreviousResponse(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t,
		`{"type":"response.created"}`,
		`{"type":"response.completed","response":{"id":"resp_1"}}`,
	)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
	turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_1", NewInput: []byte(secondTurnNew)}
	runResponsesSocketTurn(t, adaptor, turn, 7, secondTurnBody)

	accepted, received, _ := upstream.snapshot()
	require.Equal(t, 1, accepted)
	require.Len(t, received, 2)
	require.False(t, gjson.GetBytes(received[0], "previous_response_id").Exists())
	require.Equal(t, "resp_1", gjson.GetBytes(received[1], "previous_response_id").String())
	require.Equal(t, secondTurnNew, gjson.GetBytes(received[1], "input").Raw)
	require.Equal(t, "gpt-5", gjson.GetBytes(received[1], "model").String())
}

func TestDoResponsesSocketRequestSendsFullFrameOnOtherChannel(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t,
		`{"type":"response.created"}`,
		`{"type":"response.completed","response":{"id":"resp_1"}}`,
	)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
	turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_1", NewInput: []byte(secondTurnNew)}
	runResponsesSocketTurn(t, adaptor, turn, 8, secondTurnBody)

	accepted, received, _ := upstream.snapshot()
	require.Equal(t, 2, accepted)
	require.Len(t, received, 2)
	require.False(t, gjson.GetBytes(received[1], "previous_response_id").Exists())
	require.Len(t, gjson.GetBytes(received[1], "input").Array(), 3)
}

func TestDoResponsesSocketRequestResendsFullFrameWhenIncrementalFrameIsRejected(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			upstream := newFakeResponsesSocketUpstream(t)
			upstream.setReplyFor(func(frame []byte) []string {
				if gjson.GetBytes(frame, "previous_response_id").Exists() {
					return []string{`{"type":"error","status":` + strconv.Itoa(status) + `,"error":{"code":"previous_response_not_found","message":"unknown response"}}`}
				}
				return []string{
					`{"type":"response.created"}`,
					`{"type":"response.completed","response":{"id":"resp_2"}}`,
				}
			})
			adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
			turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
			defer turn.Upstream.Close()

			runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
			turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_2", NewInput: []byte(secondTurnNew)}
			lines := runResponsesSocketTurn(t, adaptor, turn, 7, secondTurnBody)

			require.Len(t, lines, 2)
			require.Equal(t, "response.created", gjson.Get(lines[0], "type").String())
			require.Equal(t, "response.completed", gjson.Get(lines[1], "type").String())

			accepted, received, _ := upstream.snapshot()
			require.Equal(t, 1, accepted)
			require.Len(t, received, 3)
			require.False(t, gjson.GetBytes(received[0], "previous_response_id").Exists())
			require.Equal(t, "resp_2", gjson.GetBytes(received[1], "previous_response_id").String())
			require.Equal(t, secondTurnNew, gjson.GetBytes(received[1], "input").Raw)
			require.False(t, gjson.GetBytes(received[2], "previous_response_id").Exists())
			require.Len(t, gjson.GetBytes(received[2], "input").Array(), 3)
		})
	}
}

func TestDoResponsesSocketRequestKeepsOtherErrorsOfAnIncrementalFrame(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			upstream := newFakeResponsesSocketUpstream(t)
			upstream.setReplyFor(func(frame []byte) []string {
				if gjson.GetBytes(frame, "previous_response_id").Exists() {
					return []string{`{"type":"error","status":` + strconv.Itoa(status) + `,"error":{"message":"busy"}}`}
				}
				return []string{
					`{"type":"response.created"}`,
					`{"type":"response.completed","response":{"id":"resp_3"}}`,
				}
			})
			adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
			turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
			defer turn.Upstream.Close()

			runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
			turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_3", NewInput: []byte(secondTurnNew)}
			c, info := newResponsesSocketTestContext(t)
			info.ChannelId = 7
			resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(secondTurnBody))

			require.NoError(t, err)
			require.True(t, served)
			require.Equal(t, status, resp.StatusCode)
			errorBody, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, "busy", gjson.GetBytes(errorBody, "error.message").String())
			_, received, _ := upstream.snapshot()
			require.Len(t, received, 2, "an error that is not about the previous response is not resent")
		})
	}
}

func TestToWebSocketURL(t *testing.T) {
	got, err := toWebSocketURL("https://api.example.com/v1/responses?api-version=1")
	require.NoError(t, err)
	require.Equal(t, "wss://api.example.com/v1/responses?api-version=1", got)

	got, err = toWebSocketURL("http://127.0.0.1:8080/v1/responses")
	require.NoError(t, err)
	require.Equal(t, "ws://127.0.0.1:8080/v1/responses", got)

	_, err = toWebSocketURL("ftp://example.com")
	require.Error(t, err)
}

func TestFormatSSEDataStripsLineBreaks(t *testing.T) {
	require.Equal(t, "data: {\"a\":1}\n\n", string(formatSSEData([]byte("{\"a\":\r\n1}"))))
}

func TestDoResponsesSocketRequestCapturesNewAndReusedAttempts(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t,
		`{"type":"response.created"}`,
		`{"type":"response.output_text.delta","delta":"hi"}`,
		`{"type":"response.completed","response":{"id":"resp_1"}}`,
	)
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url() + "/v1/responses?key=AIzaSyABCDEFGHIJKLMNWXYZ"}
	turn := &relaycommon.ResponsesSocketTurn{StreamID: "lane-1", Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	// Round 1: new WebSocket handshake + event stream
	c1, info1 := newResponsesSocketTestContext(t)
	info1.RetryIndex = 1
	info1.ChannelType = 2
	session1 := trafficcapture.NewSession(4096, true)
	common2.SetContextKey(c1, constant2.ContextKeyTrafficCapture, session1)

	resp1, served1, err := DoResponsesSocketRequest(adaptor, c1, info1, turn, strings.NewReader(`{"model":"gpt-5","input":"hi","stream":true}`))
	require.NoError(t, err)
	require.True(t, served1)
	_ = readSSEDataLines(t, resp1.Body)
	require.NoError(t, resp1.Body.Close())

	rec1 := session1.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec1.Upstream, 1)
	att1 := rec1.Upstream[0]
	require.Equal(t, trafficcapture.MethodWebSocket, att1.Method)
	require.True(t, strings.HasPrefix(att1.Url, "ws://"))
	require.Contains(t, att1.Url, "key=***WXYZ")
	require.NotContains(t, att1.Url, "AIzaSy")
	require.Equal(t, 1, att1.RetryIndex)
	require.Equal(t, 7, att1.ChannelId)
	require.Equal(t, 2, att1.ChannelType)
	require.Equal(t, http.StatusOK, att1.Status)
	require.Empty(t, att1.Error)
	require.Equal(t, []string{"***-key"}, att1.RequestHeaders["Authorization"])
	require.Equal(t, []string{"websocket"}, att1.ResponseHeaders["Upgrade"])
	require.Equal(t, "response.create", gjson.Get(att1.RequestBody.Data, "type").String())
	require.Equal(t, "lane-1", gjson.Get(att1.RequestBody.Data, "stream_id").String())
	require.Equal(t,
		"{\"type\":\"response.created\"}\n{\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n{\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\"}}",
		att1.ResponseBody.Data,
	)

	// Round 2: reused connection (no new handshake)
	c2, info2 := newResponsesSocketTestContext(t)
	info2.ChannelType = 2
	session2 := trafficcapture.NewSession(4096, true)
	common2.SetContextKey(c2, constant2.ContextKeyTrafficCapture, session2)

	resp2, served2, err := DoResponsesSocketRequest(adaptor, c2, info2, turn, strings.NewReader(`{"model":"gpt-5","input":"again","stream":true}`))
	require.NoError(t, err)
	require.True(t, served2)
	_ = readSSEDataLines(t, resp2.Body)
	require.NoError(t, resp2.Body.Close())

	rec2 := session2.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec2.Upstream, 1)
	att2 := rec2.Upstream[0]
	require.Equal(t, trafficcapture.MethodWebSocket, att2.Method)
	require.True(t, strings.HasPrefix(att2.Url, "ws://"))
	require.Contains(t, att2.Url, "key=***WXYZ")
	require.Empty(t, att2.RequestHeaders)
	require.Empty(t, att2.ResponseHeaders)
	require.Equal(t, http.StatusOK, att2.Status)
	require.Equal(t, "again", gjson.Get(att2.RequestBody.Data, "input").String())
	require.Equal(t,
		"{\"type\":\"response.created\"}\n{\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n{\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\"}}",
		att2.ResponseBody.Data,
	)
}

func TestDoResponsesSocketRequestCapturesDialFailureWithHandshakeResponse(t *testing.T) {
	rejectingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Trace", "trace-404")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"websocket unsupported"}`))
	}))
	defer rejectingServer.Close()

	adaptor := &fakeResponsesSocketAdaptor{url: rejectingServer.URL + "/v1/responses"}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	c, info := newResponsesSocketTestContext(t)
	info.RetryIndex = 0
	info.ChannelType = 1
	session := trafficcapture.NewSession(4096, true)
	common2.SetContextKey(c, constant2.ContextKeyTrafficCapture, session)

	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5"}`))
	require.NoError(t, err)
	require.False(t, served)
	require.Nil(t, resp)

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 1)
	att := rec.Upstream[0]
	require.Equal(t, trafficcapture.MethodWebSocket, att.Method)
	require.True(t, strings.HasPrefix(att.Url, "ws://"))
	require.Equal(t, http.StatusNotFound, att.Status)
	require.Contains(t, att.Error, "websocket handshake rejected with status 404")
	require.Equal(t, []string{"***-key"}, att.RequestHeaders["Authorization"])
	require.Equal(t, []string{"trace-404"}, att.ResponseHeaders["X-Upstream-Trace"])
	require.Equal(t, `{"error":"websocket unsupported"}`, att.ResponseBody.Data)

	// Once the channel is marked HTTP-only, subsequent turns make no dial attempt and record none.
	c2, info2 := newResponsesSocketTestContext(t)
	session2 := trafficcapture.NewSession(4096, true)
	common2.SetContextKey(c2, constant2.ContextKeyTrafficCapture, session2)
	_, served2, err := DoResponsesSocketRequest(adaptor, c2, info2, turn, strings.NewReader(`{"model":"gpt-5"}`))
	require.NoError(t, err)
	require.False(t, served2)
	require.Empty(t, session2.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{}).Upstream)
}

func TestDoResponsesSocketRequestCapturesContinuationRetryAsTwoAttempts(t *testing.T) {
	upstream := newFakeResponsesSocketUpstream(t)
	upstream.setReplyFor(func(frame []byte) []string {
		if gjson.GetBytes(frame, "previous_response_id").Exists() {
			return []string{`{"type":"error","status":404,"error":{"code":"previous_response_not_found","message":"unknown response"}}`}
		}
		return []string{
			`{"type":"response.created"}`,
			`{"type":"response.completed","response":{"id":"resp_1"}}`,
		}
	})
	adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
	turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	defer turn.Upstream.Close()

	runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
	turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_1", NewInput: []byte(secondTurnNew)}

	c, info := newResponsesSocketTestContext(t)
	session := trafficcapture.NewSession(4096, true)
	common2.SetContextKey(c, constant2.ContextKeyTrafficCapture, session)

	resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(secondTurnBody))
	require.NoError(t, err)
	require.True(t, served)
	_ = readSSEDataLines(t, resp.Body)
	require.NoError(t, resp.Body.Close())

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 2)

	require.Equal(t, http.StatusNotFound, rec.Upstream[0].Status)
	require.Equal(t, "resp_1", gjson.Get(rec.Upstream[0].RequestBody.Data, "previous_response_id").String())
	require.Contains(t, rec.Upstream[0].ResponseBody.Data, "previous_response_not_found")

	require.Equal(t, http.StatusOK, rec.Upstream[1].Status)
	require.False(t, gjson.Get(rec.Upstream[1].RequestBody.Data, "previous_response_id").Exists())
	require.Equal(t, "{\"type\":\"response.created\"}\n{\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\"}}", rec.Upstream[1].ResponseBody.Data)
}

func TestDoResponsesSocketRequestCapturesErrorEventAndMidStreamDisconnect(t *testing.T) {
	t.Run("error event captures status and raw payload", func(t *testing.T) {
		errorFrame := `{"type":"error","status":429,"error":{"type":"rate_limit_error","message":"slow down"}}`
		upstream := newFakeResponsesSocketUpstream(t, errorFrame)
		adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}
		turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
		defer turn.Upstream.Close()

		c, info := newResponsesSocketTestContext(t)
		session := trafficcapture.NewSession(4096, true)
		common2.SetContextKey(c, constant2.ContextKeyTrafficCapture, session)

		resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5"}`))
		require.NoError(t, err)
		require.True(t, served)
		require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
		_, _ = io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())

		rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
		require.Len(t, rec.Upstream, 1)
		require.Equal(t, http.StatusTooManyRequests, rec.Upstream[0].Status)
		require.Empty(t, rec.Upstream[0].Error)
		require.Equal(t, errorFrame, rec.Upstream[0].ResponseBody.Data)
	})

	t.Run("mid-stream disconnect records partial frames and error", func(t *testing.T) {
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
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created"}`))
		}))
		defer server.Close()

		adaptor := &fakeResponsesSocketAdaptor{url: server.URL}
		turn := &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
		defer turn.Upstream.Close()

		c, info := newResponsesSocketTestContext(t)
		session := trafficcapture.NewSession(4096, true)
		common2.SetContextKey(c, constant2.ContextKeyTrafficCapture, session)

		resp, served, err := DoResponsesSocketRequest(adaptor, c, info, turn, strings.NewReader(`{"model":"gpt-5"}`))
		require.NoError(t, err)
		require.True(t, served)
		_, readErr := io.ReadAll(resp.Body)
		require.Error(t, readErr)
		require.NoError(t, resp.Body.Close())

		rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
		require.Len(t, rec.Upstream, 1)
		require.Equal(t, http.StatusOK, rec.Upstream[0].Status)
		require.Equal(t, `{"type":"response.created"}`, rec.Upstream[0].ResponseBody.Data)
		require.NotEmpty(t, rec.Upstream[0].Error)
	})
}
