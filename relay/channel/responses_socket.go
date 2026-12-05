package channel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	common2 "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// DoResponsesSocketRequest sends one Responses turn over the session's upstream WebSocket and presents the
// events as an SSE response. served is false when no upstream socket could be obtained; requestBody is then
// untouched and the caller should send the turn over HTTP.
func DoResponsesSocketRequest(a Adaptor, c *gin.Context, info *common.RelayInfo, turn *common.ResponsesSocketTurn, requestBody io.Reader) (resp *http.Response, served bool, err error) {
	ctx := c.Request.Context()
	dial := func() (*websocket.Conn, error) {
		return dialResponsesSocket(ctx, a, c, info)
	}

	conn, reused, err := turn.Upstream.Acquire(info.ChannelId, info.ApiKey, dial)
	if err != nil {
		if !errors.Is(err, common.ErrResponsesUpstreamSocketUnavailable) {
			logger.LogWarn(c, fmt.Sprintf("responses websocket dial to channel %d failed, using HTTP for this session: %v", info.ChannelId, err))
		}
		return nil, false, nil
	}

	body, err := io.ReadAll(requestBody)
	if err != nil {
		return nil, true, fmt.Errorf("read request body failed: %w", err)
	}
	frame, incremental, err := turn.BuildFrameFor(conn, body)
	if err != nil {
		return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
	}

	if err = conn.Send(frame); err != nil {
		conn.Discard()
		if !reused {
			return nil, true, fmt.Errorf("send response.create frame failed: %w", err)
		}
		// NOTE: A reused connection may have been closed by the upstream while idle, so redial once.
		if conn, _, err = turn.Upstream.Acquire(info.ChannelId, info.ApiKey, dial); err != nil {
			return nil, true, fmt.Errorf("redial upstream websocket failed: %w", err)
		}
		if frame, incremental, err = turn.BuildFrameFor(conn, body); err != nil {
			conn.Discard()
			return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
		}
		if err = conn.Send(frame); err != nil {
			conn.Discard()
			return nil, true, fmt.Errorf("send response.create frame failed: %w", err)
		}
	}

	first, err := readFirstResponsesSocketEvent(ctx, conn)
	if err != nil {
		conn.Discard()
		return nil, true, fmt.Errorf("read upstream websocket event failed: %w", err)
	}
	if status, _, isError := common.ParseResponsesSocketErrorEvent(first); isError && incremental && common.IsRejectedContinuationStatus(status) {
		// NOTE: Upstream may no longer know the previous response, so retry once with the full history.
		if frame, err = turn.BuildCreateFrame(body); err != nil {
			return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
		}
		if err = conn.Send(frame); err != nil {
			conn.Discard()
			return nil, true, fmt.Errorf("send response.create frame failed: %w", err)
		}
		if first, err = readFirstResponsesSocketEvent(ctx, conn); err != nil {
			conn.Discard()
			return nil, true, fmt.Errorf("read upstream websocket event failed: %w", err)
		}
		incremental = false
	}
	info.UpstreamWebSocket = true
	if turn.Continues() {
		info.UpstreamContinuation = common.UpstreamContinuationOf(true, incremental)
	}
	if status, errorObject, ok := common.ParseResponsesSocketErrorEvent(first); ok {
		return newResponsesSocketErrorResponse(status, errorObject), true, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       &responsesSocketEventStream{ctx: ctx, conn: conn, first: first},
	}, true, nil
}

func dialResponsesSocket(ctx context.Context, a Adaptor, c *gin.Context, info *common.RelayInfo) (*websocket.Conn, error) {
	requestURL, err := a.GetRequestURL(info)
	if err != nil {
		return nil, fmt.Errorf("get request url failed: %w", err)
	}
	socketURL, err := toWebSocketURL(requestURL)
	if err != nil {
		return nil, err
	}

	info.UpstreamSocketHandshake = true
	header, err := buildUpstreamSocketHeader(a, c, info)
	info.UpstreamSocketHandshake = false
	if err != nil {
		return nil, err
	}
	// NOTE: The handshake has no body, so the headers that describe an HTTP body are dropped.
	header.Del("Accept")
	header.Del("Content-Type")

	dialer, err := service.NewProxyWebSocketDialer(info.ChannelSetting.Proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy websocket dialer failed: %w", err)
	}
	conn, handshakeResp, err := dialer.DialContext(ctx, socketURL, header)
	if err != nil {
		if handshakeResp != nil {
			return nil, fmt.Errorf("websocket handshake rejected with status %d: %w", handshakeResp.StatusCode, err)
		}
		return nil, fmt.Errorf("websocket dial failed: %w", err)
	}
	return conn, nil
}

func toWebSocketURL(requestURL string) (string, error) {
	if rest, ok := strings.CutPrefix(requestURL, "https://"); ok {
		return "wss://" + rest, nil
	}
	if rest, ok := strings.CutPrefix(requestURL, "http://"); ok {
		return "ws://" + rest, nil
	}
	return "", errors.New("upstream url must start with http:// or https://")
}

func readFirstResponsesSocketEvent(ctx context.Context, conn *common.ResponsesUpstreamConn) ([]byte, error) {
	if common2.RelayTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(common2.RelayTimeout)*time.Second)
		defer cancel()
	}
	return conn.ReadEvent(ctx)
}

// newResponsesSocketErrorResponse presents an upstream error event as the HTTP error response the caller already handles.
func newResponsesSocketErrorResponse(status int, errorObject []byte) *http.Response {
	body := append([]byte(`{"error":`), errorObject...)
	body = append(body, '}')
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

// responsesSocketEventStream renders upstream WebSocket events as an SSE body that ends after the turn's terminal event.
type responsesSocketEventStream struct {
	ctx      context.Context
	conn     *common.ResponsesUpstreamConn
	first    []byte
	pending  []byte
	finished bool
	closed   bool
}

func (s *responsesSocketEventStream) Read(p []byte) (int, error) {
	for len(s.pending) == 0 {
		if s.finished {
			return 0, io.EOF
		}
		event, err := s.nextEvent()
		if err != nil {
			return 0, err
		}
		s.pending = formatSSEData(event)
		s.finished = common.IsResponsesSocketTerminalEvent(event)
		if s.finished {
			if responseID, ok := common.ParseResponsesSocketCompletedEvent(event); ok {
				s.conn.RememberResponse(responseID)
			}
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

func (s *responsesSocketEventStream) nextEvent() ([]byte, error) {
	if s.first != nil {
		event := s.first
		s.first = nil
		return event, nil
	}
	return s.conn.ReadEvent(s.ctx)
}

// Close discards the connection unless the turn ended cleanly, because leftover frames would corrupt the next turn.
func (s *responsesSocketEventStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if !s.finished {
		s.conn.Discard()
	}
	return nil
}

func formatSSEData(event []byte) []byte {
	// NOTE: Raw line breaks in JSON are only formatting whitespace, and one would split the SSE data line.
	event = bytes.ReplaceAll(event, []byte("\n"), nil)
	event = bytes.ReplaceAll(event, []byte("\r"), nil)
	line := make([]byte, 0, len(event)+8)
	line = append(line, "data: "...)
	line = append(line, event...)
	return append(line, '\n', '\n')
}
