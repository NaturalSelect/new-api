package common

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	upstreamSocketWriteTimeout = 30 * time.Second
	upstreamSocketIdleTimeout  = 2 * time.Minute
	upstreamSocketEventBuffer  = 64
)

var ErrResponsesUpstreamSocketUnavailable = errors.New("upstream websocket is unavailable for this channel in this session")

// ResponsesUpstreamSocket owns the upstream WebSocket of one client session. The connection stays
// pinned to the (channel, key) that opened it and is reused by consecutive turns.
type ResponsesUpstreamSocket struct {
	mu       sync.Mutex
	conn     *ResponsesUpstreamConn
	idle     *time.Timer
	httpOnly map[int]struct{}
}

func NewResponsesUpstreamSocket() *ResponsesUpstreamSocket {
	return &ResponsesUpstreamSocket{httpOnly: make(map[int]struct{})}
}

// GetPinnedChannelID returns the channel of the live upstream connection, if any.
func (s *ResponsesUpstreamSocket) GetPinnedChannelID() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || s.conn.isClosed() {
		return 0, false
	}
	return s.conn.channelID, true
}

// Acquire returns the connection for (channelID, apiKey), reusing the pinned one when it matches and dialing otherwise.
// A failed dial keeps the previous connection and makes the channel HTTP-only for the rest of the session.
func (s *ResponsesUpstreamSocket) Acquire(channelID int, apiKey string, dial func() (*websocket.Conn, error)) (conn *ResponsesUpstreamConn, reused bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.httpOnly[channelID]; ok {
		return nil, false, ErrResponsesUpstreamSocketUnavailable
	}
	if s.conn != nil && !s.conn.isClosed() && s.conn.channelID == channelID && s.conn.apiKey == apiKey {
		s.stopIdleTimerLocked()
		s.conn.dropStaleEvents()
		return s.conn, true, nil
	}

	ws, err := dial()
	if err != nil {
		s.httpOnly[channelID] = struct{}{}
		return nil, false, err
	}
	s.closeLocked()
	s.conn = newResponsesUpstreamConn(s, ws, channelID, apiKey)
	return s.conn, false, nil
}

// NOTE: Only Acquire cancels idle expiry, so an HTTP-only turn cannot extend an unused socket's lifetime.
func (s *ResponsesUpstreamSocket) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || s.idle != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(upstreamSocketIdleTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		// NOTE: A stopped callback may already be waiting for the lock when another turn takes the connection.
		if s.idle == timer {
			s.closeLocked()
		}
	})
	s.idle = timer
}

func (s *ResponsesUpstreamSocket) stopIdleTimerLocked() {
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
}

func (s *ResponsesUpstreamSocket) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

func (s *ResponsesUpstreamSocket) closeLocked() {
	s.stopIdleTimerLocked()
	if s.conn != nil {
		s.conn.close()
		s.conn = nil
	}
}

func (s *ResponsesUpstreamSocket) forget(conn *ResponsesUpstreamConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == conn {
		s.stopIdleTimerLocked()
		s.conn = nil
	}
}

// ResponsesUpstreamConn reads upstream frames in the background so ping/close frames are handled while idle.
type ResponsesUpstreamConn struct {
	owner     *ResponsesUpstreamSocket
	ws        *websocket.Conn
	channelID int
	apiKey    string

	events    chan []byte
	closed    chan struct{}
	readDone  chan struct{}
	readErr   error
	writeMu   sync.Mutex
	closeOnce sync.Once

	heldMu         sync.Mutex
	heldResponseID string
}

func newResponsesUpstreamConn(owner *ResponsesUpstreamSocket, ws *websocket.Conn, channelID int, apiKey string) *ResponsesUpstreamConn {
	conn := &ResponsesUpstreamConn{
		owner:     owner,
		ws:        ws,
		channelID: channelID,
		apiKey:    apiKey,
		events:    make(chan []byte, upstreamSocketEventBuffer),
		closed:    make(chan struct{}),
		readDone:  make(chan struct{}),
	}
	StartResponsesSocketHeartbeat(ws, conn.closed)
	go conn.readLoop()
	return conn
}

func (c *ResponsesUpstreamConn) readLoop() {
	defer c.Discard()
	defer close(c.readDone)
	for {
		messageType, data, err := c.ws.ReadMessage()
		if err != nil {
			c.readErr = err
			return
		}
		if messageType != websocket.TextMessage {
			continue
		}
		select {
		case c.events <- data:
		case <-c.closed:
			return
		}
	}
}

func (c *ResponsesUpstreamConn) Send(frame []byte) error {
	// NOTE: Upstream state is untrusted from the moment a new turn starts until that turn completes.
	c.RememberResponse("")
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(upstreamSocketWriteTimeout))
	return c.ws.WriteMessage(websocket.TextMessage, frame)
}

func (c *ResponsesUpstreamConn) HoldsResponse(responseID string) bool {
	if responseID == "" || c.isClosed() {
		return false
	}
	c.heldMu.Lock()
	defer c.heldMu.Unlock()
	return c.heldResponseID == responseID
}

func (c *ResponsesUpstreamConn) RememberResponse(responseID string) {
	c.heldMu.Lock()
	defer c.heldMu.Unlock()
	c.heldResponseID = responseID
}

// ReadEvent returns the next text frame; it fails once ctx is done or the connection is gone and drained.
func (c *ResponsesUpstreamConn) ReadEvent(ctx context.Context) ([]byte, error) {
	select {
	case event := <-c.events:
		return event, nil
	default:
	}
	select {
	case event := <-c.events:
		return event, nil
	case <-c.readDone:
		select {
		case event := <-c.events:
			return event, nil
		default:
			return nil, c.readErr
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Discard closes the connection and detaches it from the session; use it when a turn did not end cleanly.
func (c *ResponsesUpstreamConn) Discard() {
	c.close()
	c.owner.forget(c)
}

func (c *ResponsesUpstreamConn) close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.ws.Close()
	})
}

func (c *ResponsesUpstreamConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	case <-c.readDone:
		return true
	default:
		return false
	}
}

// dropStaleEvents discards frames left over from a previous turn.
func (c *ResponsesUpstreamConn) dropStaleEvents() {
	for {
		select {
		case <-c.events:
		default:
			return
		}
	}
}
