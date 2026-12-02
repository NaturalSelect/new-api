package channel

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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

// fakeResponsesSocketUpstream answers every received frame with the scripted events.
type fakeResponsesSocketUpstream struct {
	server   *httptest.Server
	mu       sync.Mutex
	accepted int
	received [][]byte
	headers  []http.Header
	reply    [][]byte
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
			upstream.mu.Unlock()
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
