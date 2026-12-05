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
	constant2 "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type responsesSocketDialResult struct {
	socketURL       string
	requestHeader   http.Header
	handshakeHeader http.Header
}

// DoResponsesSocketRequest sends one Responses turn over the session's upstream WebSocket and presents the
// events as an SSE response. served is false when no upstream socket could be obtained; requestBody is then
// untouched and the caller should send the turn over HTTP.
func DoResponsesSocketRequest(a Adaptor, c *gin.Context, info *common.RelayInfo, turn *common.ResponsesSocketTurn, requestBody io.Reader) (resp *http.Response, served bool, err error) {
	ctx := c.Request.Context()
	session := getTrafficCaptureSession(c)
	var lastDial *responsesSocketDialResult
	dial := func() (*websocket.Conn, error) {
		conn, result, dialErr := dialResponsesSocket(ctx, a, c, info, session)
		lastDial = result
		return conn, dialErr
	}

	conn, reused, err := turn.Upstream.Acquire(info.ChannelId, info.ApiKey, dial)
	if err != nil {
		if !errors.Is(err, common.ErrResponsesUpstreamSocketUnavailable) {
			logger.LogWarn(c, fmt.Sprintf("responses websocket dial to channel %d failed, using HTTP for this session: %v", info.ChannelId, err))
		}
		return nil, false, nil
	}

	socketURL := ""
	if lastDial != nil {
		socketURL = lastDial.socketURL
	} else if session != nil {
		socketURL, _ = resolveResponsesSocketURL(a, info)
	}

	body, err := io.ReadAll(requestBody)
	if err != nil {
		return nil, true, fmt.Errorf("read request body failed: %w", err)
	}
	frame, incremental, err := turn.BuildFrameFor(conn, body)
	if err != nil {
		return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
	}

	attempt := beginResponsesSocketAttempt(session, info, socketURL, lastDial, frame)
	if err = conn.Send(frame); err != nil {
		conn.Discard()
		sendErr := fmt.Errorf("send response.create frame failed: %w", err)
		attempt.SetError(sendErr)
		if !reused {
			return nil, true, sendErr
		}
		// NOTE: A reused connection may have been closed by the upstream while idle, so redial once.
		lastDial = nil
		if conn, _, err = turn.Upstream.Acquire(info.ChannelId, info.ApiKey, dial); err != nil {
			return nil, true, fmt.Errorf("redial upstream websocket failed: %w", err)
		}
		if lastDial != nil {
			socketURL = lastDial.socketURL
		}
		if frame, incremental, err = turn.BuildFrameFor(conn, body); err != nil {
			conn.Discard()
			return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
		}
		attempt = beginResponsesSocketAttempt(session, info, socketURL, lastDial, frame)
		if err = conn.Send(frame); err != nil {
			conn.Discard()
			sendErr = fmt.Errorf("send response.create frame failed: %w", err)
			attempt.SetError(sendErr)
			return nil, true, sendErr
		}
	}

	first, err := readFirstResponsesSocketEvent(ctx, conn)
	if err != nil {
		conn.Discard()
		readErr := fmt.Errorf("read upstream websocket event failed: %w", err)
		attempt.SetError(readErr)
		return nil, true, readErr
	}
	if status, _, isError := common.ParseResponsesSocketErrorEvent(first); isError && incremental && common.IsRejectedContinuationStatus(status) {
		attempt.SetStatus(status)
		attempt.WriteResponseFrame(first)
		// NOTE: Upstream may no longer know the previous response, so retry once with the full history.
		if frame, err = turn.BuildCreateFrame(body); err != nil {
			return nil, true, fmt.Errorf("build response.create frame failed: %w", err)
		}
		attempt = beginResponsesSocketAttempt(session, info, socketURL, nil, frame)
		if err = conn.Send(frame); err != nil {
			conn.Discard()
			sendErr := fmt.Errorf("send response.create frame failed: %w", err)
			attempt.SetError(sendErr)
			return nil, true, sendErr
		}
		if first, err = readFirstResponsesSocketEvent(ctx, conn); err != nil {
			conn.Discard()
			readErr := fmt.Errorf("read upstream websocket event failed: %w", err)
			attempt.SetError(readErr)
			return nil, true, readErr
		}
		incremental = false
	}
	info.UpstreamWebSocket = true
	if turn.Continues() {
		info.UpstreamContinuation = common.UpstreamContinuationOf(true, incremental)
	}
	if status, errorObject, ok := common.ParseResponsesSocketErrorEvent(first); ok {
		attempt.SetStatus(status)
		attempt.WriteResponseFrame(first)
		return newResponsesSocketErrorResponse(status, errorObject), true, nil
	}
	attempt.SetStatus(http.StatusOK)
	attempt.WriteResponseFrame(first)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       &responsesSocketEventStream{ctx: ctx, conn: conn, first: first, capture: attempt},
	}, true, nil
}

func getTrafficCaptureSession(c *gin.Context) *trafficcapture.Session {
	session, _ := common2.GetContextKeyType[*trafficcapture.Session](c, constant2.ContextKeyTrafficCapture)
	return session
}

func resolveResponsesSocketURL(a Adaptor, info *common.RelayInfo) (string, error) {
	requestURL, err := a.GetRequestURL(info)
	if err != nil {
		return "", fmt.Errorf("get request url failed: %w", err)
	}
	return toWebSocketURL(requestURL)
}

func beginResponsesSocketAttempt(session *trafficcapture.Session, info *common.RelayInfo, socketURL string, dialInfo *responsesSocketDialResult, frame []byte) *trafficcapture.UpstreamRecorder {
	if session == nil {
		return nil
	}
	var reqHeader http.Header
	var respHeader http.Header
	if dialInfo != nil {
		socketURL = dialInfo.socketURL
		reqHeader = dialInfo.requestHeader
		respHeader = dialInfo.handshakeHeader
	}
	attempt := session.BeginUpstreamExchange(trafficcapture.MethodWebSocket, socketURL, reqHeader, info.RetryIndex, info.ChannelId, info.ChannelType)
	attempt.WriteRequest(frame)
	attempt.SetResponseHeaders(respHeader)
	return attempt
}

func dialResponsesSocket(ctx context.Context, a Adaptor, c *gin.Context, info *common.RelayInfo, session *trafficcapture.Session) (*websocket.Conn, *responsesSocketDialResult, error) {
	socketURL, err := resolveResponsesSocketURL(a, info)
	if err != nil {
		return nil, nil, err
	}

	info.UpstreamSocketHandshake = true
	header, err := buildUpstreamSocketHeader(a, c, info)
	info.UpstreamSocketHandshake = false
	if err != nil {
		return nil, nil, err
	}
	// NOTE: The handshake has no body, so the headers that describe an HTTP body are dropped.
	header.Del("Accept")
	header.Del("Content-Type")

	dialer, err := service.NewProxyWebSocketDialer(info.ChannelSetting.Proxy)
	if err != nil {
		return nil, nil, fmt.Errorf("new proxy websocket dialer failed: %w", err)
	}
	conn, handshakeResp, err := dialer.DialContext(ctx, socketURL, header)
	if handshakeResp != nil && handshakeResp.Body != nil {
		defer handshakeResp.Body.Close()
	}
	if err != nil {
		var dialErr error
		if handshakeResp != nil {
			dialErr = fmt.Errorf("websocket handshake rejected with status %d: %w", handshakeResp.StatusCode, err)
		} else {
			dialErr = fmt.Errorf("websocket dial failed: %w", err)
		}
		attempt := session.BeginUpstreamExchange(trafficcapture.MethodWebSocket, socketURL, header, info.RetryIndex, info.ChannelId, info.ChannelType)
		if handshakeResp != nil {
			attempt.SetStatus(handshakeResp.StatusCode)
			attempt.SetResponseHeaders(handshakeResp.Header)
			attempt.CopyResponseBody(handshakeResp.Body)
		}
		attempt.SetError(dialErr)
		return nil, nil, dialErr
	}
	result := &responsesSocketDialResult{
		socketURL:     socketURL,
		requestHeader: header,
	}
	if handshakeResp != nil {
		result.handshakeHeader = handshakeResp.Header
	}
	return conn, result, nil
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
	capture  *trafficcapture.UpstreamRecorder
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
	event, err := s.conn.ReadEvent(s.ctx)
	if err != nil {
		s.capture.SetError(err)
		return nil, err
	}
	s.capture.WriteResponseFrame(event)
	return event, nil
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
