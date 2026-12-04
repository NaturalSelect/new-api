package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type capturedTurnRequest struct {
	method   string
	path     string
	header   http.Header
	body     []byte
	hasTurn  bool
	streamID string

	continuation *relaycommon.ResponsesSocketContinuation
}

type fakeTurnHandler struct {
	mu       sync.Mutex
	requests []capturedTurnRequest
}

func (h *fakeTurnHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	turn := relaycommon.GetResponsesSocketTurn(r.Context())
	captured := capturedTurnRequest{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), body: body, hasTurn: turn != nil}
	if turn != nil {
		captured.streamID = turn.StreamID
		captured.continuation = turn.Continuation
	}
	h.mu.Lock()
	h.requests = append(h.requests, captured)
	h.mu.Unlock()

	switch gjson.GetBytes(body, "model").String() {
	case "sse":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, ": PING\n\n")
		_, _ = io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\"}\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\"}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	case "conversation":
		replyID := gjson.GetBytes(body, "reply_id").String()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `data: {"type":"response.output_item.done","item":{"id":"msg_`+replyID+`","type":"message","role":"assistant","content":"answer-`+replyID+`"}}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"id":"`+replyID+`"}}`+"\n\n")
	case "json-error":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"bad input","type":"invalid_request_error"}}`)
	case "stream-error":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"upstream broke\",\"type\":\"server_error\"}}\n\ndata: [DONE]\n\n")
	case "silent":
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"no channel"}`)
	}
}

func (h *fakeTurnHandler) captured() []capturedTurnRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]capturedTurnRequest(nil), h.requests...)
}

func dialResponsesSocketSession(t *testing.T, handler http.Handler) *websocket.Conn {
	t.Helper()
	gin.SetMode(gin.TestMode)
	return dialResponsesSocketEngine(t, gin.New(), handler)
}

// dialResponsesSocketEngine serves GET /v1/responses on engine and connects a client to it.
func dialResponsesSocketEngine(t *testing.T, engine *gin.Engine, turnHandler http.Handler) *websocket.Conn {
	t.Helper()
	engine.GET("/v1/responses", func(c *gin.Context) {
		ws, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		ServeResponsesSocket(c, ws, turnHandler)
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)

	header := http.Header{"Authorization": []string{"Bearer sk-client"}, "Accept-Encoding": []string{"gzip"}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", header)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// readTurnEvents reads frames until the turn's terminal event and returns them.
func readTurnEvents(t *testing.T, conn *websocket.Conn) []string {
	t.Helper()
	var events []string
	for {
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
		_, frame, err := conn.ReadMessage()
		require.NoError(t, err)
		events = append(events, string(frame))
		if relaycommon.IsResponsesSocketTerminalEvent(frame) {
			return events
		}
	}
}

func TestResponsesSocketSessionForwardsSSEEventsAsFrames(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"sse","input":"hi","stream_id":"lane-1"}`)))
	events := readTurnEvents(t, conn)

	require.Len(t, events, 3)
	for _, event := range events {
		require.Equal(t, "lane-1", gjson.Get(event, "stream_id").String())
	}
	require.Equal(t, "response.created", gjson.Get(events[0], "type").String())
	require.Equal(t, "hi", gjson.Get(events[1], "delta").String())
	require.Equal(t, "response.completed", gjson.Get(events[2], "type").String())

	requests := handler.captured()
	require.Len(t, requests, 1)
	request := requests[0]
	require.Equal(t, http.MethodPost, request.method)
	require.Equal(t, "/v1/responses", request.path)
	require.True(t, request.hasTurn)
	require.Equal(t, "lane-1", request.streamID)
	require.Equal(t, "Bearer sk-client", request.header.Get("Authorization"))
	require.Equal(t, "application/json", request.header.Get("Content-Type"))
	require.Empty(t, request.header.Get("Accept-Encoding"))
	require.Empty(t, request.header.Get("Upgrade"))
	for name := range request.header {
		require.False(t, strings.HasPrefix(strings.ToLower(name), "sec-websocket-"), name)
	}
	require.True(t, gjson.GetBytes(request.body, "stream").Bool())
	require.False(t, gjson.GetBytes(request.body, "type").Exists())
	require.False(t, gjson.GetBytes(request.body, "stream_id").Exists())
}

func TestResponsesSocketSessionTurnsErrorResponsesIntoErrorEvents(t *testing.T) {
	tests := []struct {
		name       string
		model      string
		wantStatus int64
		wantText   string
	}{
		{name: "json error response", model: "json-error", wantStatus: http.StatusBadRequest, wantText: "bad input"},
		{name: "in-stream error", model: "stream-error", wantStatus: http.StatusInternalServerError, wantText: "upstream broke"},
		{name: "plain message body", model: "plain", wantStatus: http.StatusServiceUnavailable, wantText: "no channel"},
		{name: "empty response", model: "silent", wantStatus: http.StatusBadGateway, wantText: "without a final response event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := dialResponsesSocketSession(t, &fakeTurnHandler{})

			require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"`+tt.model+`"}`)))
			events := readTurnEvents(t, conn)

			require.Len(t, events, 1)
			require.Equal(t, "error", gjson.Get(events[0], "type").String())
			require.Equal(t, tt.wantStatus, gjson.Get(events[0], "status").Int())
			require.Contains(t, gjson.Get(events[0], "error.message").String(), tt.wantText)
		})
	}
}

func TestResponsesSocketSessionRejectsInvalidFramesAndStaysUsable(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	for _, frame := range []string{`not json`, `{"type":"response.steer"}`, `{"type":"response.create","model":"sse","background":true}`} {
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
		events := readTurnEvents(t, conn)
		require.Len(t, events, 1, frame)
		require.Equal(t, int64(http.StatusBadRequest), gjson.Get(events[0], "status").Int(), frame)
	}
	require.Empty(t, handler.captured(), "invalid frames must not reach the relay chain")

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"sse"}`)))
	events := readTurnEvents(t, conn)
	require.Equal(t, "response.completed", gjson.Get(events[len(events)-1], "type").String())
}

func TestResponsesSocketSessionRunsTurnsInArrivalOrder(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"sse","input":"first"}`)))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"sse","input":"second"}`)))

	require.Len(t, readTurnEvents(t, conn), 3)
	require.Len(t, readTurnEvents(t, conn), 3)

	requests := handler.captured()
	require.Len(t, requests, 2)
	require.Equal(t, "first", gjson.GetBytes(requests[0].body, "input").String())
	require.Equal(t, "second", gjson.GetBytes(requests[1].body, "input").String())
}

func TestResponsesSocketSessionReplaysTurnsThroughTheGinEngine(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/v1/responses", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer sk-client" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "invalid token", "type": "authentication_error"}})
			return
		}
		helper.SetEventStreamHeaders(c)
		_ = helper.StringData(c, `{"type":"response.created"}`)
		_ = helper.StringData(c, `{"type":"response.completed"}`)
		helper.Done(c)
	})
	conn := dialResponsesSocketEngine(t, engine, engine)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5","stream_id":"lane-2"}`)))
	events := readTurnEvents(t, conn)

	require.Len(t, events, 2)
	require.Equal(t, "response.created", gjson.Get(events[0], "type").String())
	require.Equal(t, "lane-2", gjson.Get(events[1], "stream_id").String())
	require.Equal(t, "response.completed", gjson.Get(events[1], "type").String())
}

func sendConversationTurn(t *testing.T, conn *websocket.Conn, frame string) {
	t.Helper()
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
	events := readTurnEvents(t, conn)
	require.Equal(t, "response.completed", gjson.Get(events[len(events)-1], "type").String())
}

func TestResponsesSocketSessionExpandsIncrementalInput(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_a1","input":"first"}`)
	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_a2","previous_response_id":"resp_sess_a1","input":[{"type":"message","role":"user","content":"second"}]}`)

	requests := handler.captured()
	require.Len(t, requests, 2)
	require.Nil(t, requests[0].continuation)

	second := requests[1]
	require.False(t, gjson.GetBytes(second.body, "previous_response_id").Exists())
	require.JSONEq(t, `[
		{"type":"message","role":"user","content":"first"},
		{"type":"message","role":"assistant","content":"answer-resp_sess_a1"},
		{"type":"message","role":"user","content":"second"}
	]`, gjson.GetBytes(second.body, "input").Raw)
	require.NotNil(t, second.continuation)
	require.Equal(t, "resp_sess_a1", second.continuation.PreviousResponseID)
	require.JSONEq(t, `[{"type":"message","role":"user","content":"second"}]`, string(second.continuation.NewInput))
}

func TestResponsesSocketSessionPassesUnknownPreviousResponseThrough(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_b1","previous_response_id":"resp_sess_unknown","input":"x"}`)

	requests := handler.captured()
	require.Len(t, requests, 1)
	require.Equal(t, "resp_sess_unknown", gjson.GetBytes(requests[0].body, "previous_response_id").String())
	require.Equal(t, "x", gjson.GetBytes(requests[0].body, "input").String())
	require.Nil(t, requests[0].continuation)
}

func TestResponsesSocketSessionFailedTurnKeepsPreviousResponseContinuable(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_c1","input":"first"}`)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"json-error","previous_response_id":"resp_sess_c1","input":"broken"}`)))
	require.Equal(t, "error", gjson.Get(readTurnEvents(t, conn)[0], "type").String())
	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_c2","previous_response_id":"resp_sess_c1","input":"retry"}`)

	requests := handler.captured()
	require.Len(t, requests, 3)
	require.JSONEq(t, `[
		{"type":"message","role":"user","content":"first"},
		{"type":"message","role":"assistant","content":"answer-resp_sess_c1"},
		{"type":"message","role":"user","content":"retry"}
	]`, gjson.GetBytes(requests[2].body, "input").Raw)
}

func TestResponsesSocketSessionContinuesAfterReconnect(t *testing.T) {
	handler := &fakeTurnHandler{}
	first := dialResponsesSocketSession(t, handler)
	sendConversationTurn(t, first, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_d1","input":"first"}`)
	require.NoError(t, first.Close())

	second := dialResponsesSocketSession(t, handler)
	sendConversationTurn(t, second, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_d2","previous_response_id":"resp_sess_d1","input":"again"}`)

	requests := handler.captured()
	require.Len(t, requests, 2)
	require.NotNil(t, requests[1].continuation)
	require.Equal(t, "resp_sess_d1", requests[1].continuation.PreviousResponseID)
	require.Len(t, gjson.GetBytes(requests[1].body, "input").Array(), 3)
}

func TestResponsesSocketSessionRejectsContinuingFromSupersededResponse(t *testing.T) {
	handler := &fakeTurnHandler{}
	conn := dialResponsesSocketSession(t, handler)

	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_e1","input":"first"}`)
	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_e2","previous_response_id":"resp_sess_e1","input":"second"}`)
	sendConversationTurn(t, conn, `{"type":"response.create","model":"conversation","reply_id":"resp_sess_e3","previous_response_id":"resp_sess_e1","input":"fork"}`)

	requests := handler.captured()
	require.Len(t, requests, 3)
	require.Equal(t, "resp_sess_e1", gjson.GetBytes(requests[2].body, "previous_response_id").String())
	require.Nil(t, requests[2].continuation)
}
