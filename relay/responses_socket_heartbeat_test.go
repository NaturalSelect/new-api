package relay

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// NOTE: net.Pipe lets synctest advance the real heartbeat and idle timers without waiting on network I/O.
type socketPipeWriter struct {
	*httptest.ResponseRecorder
	conn net.Conn
	rw   *bufio.ReadWriter
}

func (w socketPipeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, w.rw, nil
}

func responsesSocketPair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	local, remote := net.Pipe()
	t.Cleanup(func() {
		_ = local.Close()
		_ = remote.Close()
	})
	dialer := websocket.Dialer{NetDial: func(string, string) (net.Conn, error) { return local, nil }}
	var client *websocket.Conn
	var dialErr error
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		client, _, dialErr = dialer.Dial("ws://localhost/v1/responses", nil)
	}()
	rw := bufio.NewReadWriter(bufio.NewReader(remote), bufio.NewWriter(remote))
	req, err := http.ReadRequest(rw.Reader)
	require.NoError(t, err)
	server, err := (&websocket.Upgrader{}).Upgrade(socketPipeWriter{httptest.NewRecorder(), remote, rw}, req, nil)
	require.NoError(t, err)
	<-ready
	require.NoError(t, dialErr)
	return client, server
}

func startResponsesPipeSession(t *testing.T, handler http.Handler) *websocket.Conn {
	t.Helper()
	client, server := responsesSocketPair(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	go func() {
		defer server.Close()
		ServeResponsesSocket(c, server, handler)
	}()
	return client
}

func TestResponsesSocketSkipsOnlyInternalSSEHeartbeat(t *testing.T) {
	req := &dto.OpenAIResponsesRequest{Stream: new(true)}
	info := relaycommon.GenRelayInfoResponses(newTransportTestContext(nil), req)
	require.False(t, info.DisablePing)
	info = relaycommon.GenRelayInfoResponses(newTransportTestContext(&relaycommon.ResponsesSocketTurn{}), req)
	require.True(t, info.DisablePing)
}

func TestResponsesSocketHeartbeatDuringTurnAndIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const turnTime = 11*time.Minute + time.Second
		client := startResponsesPipeSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(turnTime)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\"}\n\n")
		}))
		pings := 0
		pong := client.PingHandler()
		client.SetPingHandler(func(data string) error {
			pings++
			return pong(data)
		})
		start := time.Now()
		require.NoError(t, client.SetReadDeadline(start.Add(22*time.Minute)))
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","input":"hi"}`)))
		_, frame, err := client.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, "response.completed", gjson.GetBytes(frame, "type").String())
		require.Equal(t, 22, pings)
		_, _, err = client.ReadMessage()
		require.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "%v", err)
		require.Equal(t, turnTime+10*time.Minute, time.Since(start))
		require.Equal(t, 42, pings)
	})
}

func TestResponsesSocketMissingPongCancelsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled := make(chan struct{})
		client := startResponsesPipeSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			close(cancelled)
		}))
		client.SetPingHandler(func(string) error { return nil })
		start := time.Now()
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create"}`)))
		go func() { _, _, _ = client.ReadMessage() }()
		select {
		case <-cancelled:
			require.Equal(t, 90*time.Second, time.Since(start))
		case <-time.After(2 * time.Minute):
			t.Fatal("missing Pong did not cancel the active turn")
		}
	})
}

func TestResponsesSocketUpstreamIdleExpiryAndReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		socket := relaycommon.NewResponsesUpstreamSocket()
		defer socket.Close()
		ws, peer := responsesSocketPair(t)
		go func() { _, _, _ = peer.ReadMessage() }()
		dial := func() (*websocket.Conn, error) { return ws, nil }
		conn, _, err := socket.Acquire(1, "key", dial)
		require.NoError(t, err)
		conn.RememberResponse("resp_1")
		socket.Release()
		time.Sleep(time.Minute)
		reused, ok, err := socket.Acquire(1, "key", dial)
		require.NoError(t, err)
		require.True(t, ok)
		require.Same(t, conn, reused)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute+time.Second)
		defer cancel()
		_, err = conn.ReadEvent(ctx)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.True(t, conn.HoldsResponse("resp_1"))
		socket.Release()
		time.Sleep(time.Minute)
		socket.Release()
		time.Sleep(time.Minute - time.Second)
		require.True(t, conn.HoldsResponse("resp_1"))
		time.Sleep(time.Second)
		synctest.Wait()
		_, pinned := socket.GetPinnedChannelID()
		require.False(t, pinned)
		require.False(t, conn.HoldsResponse("resp_1"))

		ws, _ = responsesSocketPair(t)
		fresh, ok, err := socket.Acquire(1, "key", dial)
		require.NoError(t, err)
		require.False(t, ok)
		turn := relaycommon.ResponsesSocketTurn{Continuation: &relaycommon.ResponsesSocketContinuation{
			PreviousResponseID: "resp_1", NewInput: []byte(`["next"]`),
		}}
		frame, incremental, err := turn.BuildFrameFor(fresh, []byte(`{"input":["first","next"]}`))
		require.NoError(t, err)
		require.False(t, incremental)
		require.JSONEq(t, `["first","next"]`, gjson.GetBytes(frame, "input").Raw)
	})
}

func TestResponsesSocketUpstreamMissingPongUnpins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		socket := relaycommon.NewResponsesUpstreamSocket()
		defer socket.Close()
		ws, peer := responsesSocketPair(t)
		peer.SetPingHandler(func(string) error { return nil })
		go func() { _, _, _ = peer.ReadMessage() }()
		conn, _, err := socket.Acquire(1, "key", func() (*websocket.Conn, error) { return ws, nil })
		require.NoError(t, err)
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		_, err = conn.ReadEvent(ctx)
		require.Error(t, err)
		require.Equal(t, 90*time.Second, time.Since(start))
		_, pinned := socket.GetPinnedChannelID()
		require.False(t, pinned)
	})
}

func TestResponsesSocketDisabledHeartbeatStillExpires(t *testing.T) {
	settings := operation_setting.GetGeneralSetting()
	old := settings.PingIntervalEnabled
	settings.PingIntervalEnabled = false
	defer func() { settings.PingIntervalEnabled = old }()
	synctest.Test(t, func(t *testing.T) {
		client := startResponsesPipeSession(t, &fakeTurnHandler{})
		client.SetPingHandler(func(string) error { return io.ErrUnexpectedEOF })
		start := time.Now()
		require.NoError(t, client.SetReadDeadline(start.Add(11*time.Minute)))
		_, _, err := client.ReadMessage()
		require.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "%v", err)
		require.Equal(t, 10*time.Minute, time.Since(start))
	})
}
