package common

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// newEchoSocketServer accepts WebSocket connections and sends each received frame back wrapped in a tagged reply.
func newEchoSocketServer(t *testing.T) (url string, accepted *atomic.Int32) {
	t.Helper()
	counter := &atomic.Int32{}
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		counter.Add(1)
		defer conn.Close()
		for {
			messageType, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(messageType, append([]byte("echo:"), data...))
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http"), counter
}

func dialEchoSocket(url string) func() (*websocket.Conn, error) {
	return func() (*websocket.Conn, error) {
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		return conn, err
	}
}

func readEvent(t *testing.T, conn *ResponsesUpstreamConn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	event, err := conn.ReadEvent(ctx)
	require.NoError(t, err)
	return string(event)
}

func TestResponsesUpstreamSocketReusesConnectionForSameChannelAndKey(t *testing.T) {
	url, accepted := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	first, reused, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.False(t, reused)
	require.NoError(t, first.Send([]byte("one")))
	require.Equal(t, "echo:one", readEvent(t, first))

	second, reused, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.True(t, reused)
	require.Same(t, first, second)
	require.Equal(t, int32(1), accepted.Load())

	channelID, ok := socket.GetPinnedChannelID()
	require.True(t, ok)
	require.Equal(t, 1, channelID)
}

func TestResponsesUpstreamSocketRepinsOnOtherChannelOrKey(t *testing.T) {
	url, accepted := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	// NOTE: Dial can return before the server increments its post-upgrade counter.
	checkEcho := func(conn *ResponsesUpstreamConn) {
		t.Helper()
		require.NoError(t, conn.Send([]byte("ping")))
		require.Equal(t, "echo:ping", readEvent(t, conn))
	}
	first, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	checkEcho(first)

	otherKey, reused, err := socket.Acquire(1, "key-b", dialEchoSocket(url))
	require.NoError(t, err)
	require.False(t, reused)
	require.NotSame(t, first, otherKey)
	checkEcho(otherKey)

	otherChannel, reused, err := socket.Acquire(2, "key-b", dialEchoSocket(url))
	require.NoError(t, err)
	require.False(t, reused)
	require.NotSame(t, otherKey, otherChannel)
	checkEcho(otherChannel)
	require.Equal(t, int32(3), accepted.Load())

	channelID, ok := socket.GetPinnedChannelID()
	require.True(t, ok)
	require.Equal(t, 2, channelID)
	require.True(t, first.isClosed())
}

func TestResponsesUpstreamSocketFailedDialKeepsConnectionAndMarksChannelHTTPOnly(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	pinned, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)

	dials := 0
	failingDial := func() (*websocket.Conn, error) {
		dials++
		return nil, errors.New("handshake rejected")
	}
	_, _, err = socket.Acquire(2, "key-b", failingDial)
	require.Error(t, err)
	_, _, err = socket.Acquire(2, "key-b", failingDial)
	require.ErrorIs(t, err, ErrResponsesUpstreamSocketUnavailable)
	require.Equal(t, 1, dials, "a channel that failed once must not be dialed again in the session")

	channelID, ok := socket.GetPinnedChannelID()
	require.True(t, ok)
	require.Equal(t, 1, channelID)
	require.False(t, pinned.isClosed())
}

func TestResponsesUpstreamConnDiscardDetachesFromSocket(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	conn.Discard()

	_, ok := socket.GetPinnedChannelID()
	require.False(t, ok)

	again, reused, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.False(t, reused)
	require.NotSame(t, conn, again)
}

func TestResponsesUpstreamSocketReuseDropsStaleEvents(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.NoError(t, conn.Send([]byte("left-over")))
	require.Eventually(t, func() bool { return len(conn.events) == 1 }, 3*time.Second, 5*time.Millisecond)

	reacquired, reused, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.True(t, reused)

	require.NoError(t, reacquired.Send([]byte("fresh")))
	require.Equal(t, "echo:fresh", readEvent(t, reacquired))
}

func TestResponsesUpstreamConnHoldsRememberedResponseUntilNextSend(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	require.False(t, conn.HoldsResponse("resp_1"))

	conn.RememberResponse("resp_1")
	require.True(t, conn.HoldsResponse("resp_1"))
	require.False(t, conn.HoldsResponse("resp_2"))

	require.NoError(t, conn.Send([]byte("next-turn")))
	require.False(t, conn.HoldsResponse("resp_1"))
}

func TestResponsesUpstreamConnHoldsNothingForEmptyIDOrClosedConnection(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)

	conn.RememberResponse("")
	require.False(t, conn.HoldsResponse(""))

	conn.RememberResponse("resp_1")
	require.True(t, conn.HoldsResponse("resp_1"))
	conn.Discard()
	require.False(t, conn.HoldsResponse("resp_1"))
}

func TestResponsesUpstreamConnReadEventReportsContextAndDisconnect(t *testing.T) {
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	defer socket.Close()

	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = conn.ReadEvent(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	require.NoError(t, conn.ws.Close())
	_, err = conn.ReadEvent(context.Background())
	require.Error(t, err)
	require.Eventually(t, conn.isClosed, 3*time.Second, 5*time.Millisecond)
}
