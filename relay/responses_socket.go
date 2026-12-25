package relay

import (
	"bytes"
	"cmp"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/traffic_capture_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	responsesSocketQueueSize    = 16
	responsesSocketWriteTimeout = 30 * time.Second
	responsesSocketIdleTimeout  = 10 * time.Minute
	responsesSocketMaxErrorBody = 64 << 10
	defaultMaxRequestBodyMB     = 32
)

// enqueueTrafficCapture is a variable so tests can observe records without a database writer.
var enqueueTrafficCapture = service.EnqueueTrafficCapture

type responsesSocketRequest struct {
	turn  *relaycommon.ResponsesSocketTurn
	body  []byte
	frame []byte
}

// responsesSocketSession serves one client Responses WebSocket. Every response.create frame is replayed as a
// streaming POST through turnHandler, so authentication, channel selection, billing and retries behave exactly
// as for HTTP, and the resulting SSE events are written back as frames.
type responsesSocketSession struct {
	ctx         context.Context
	cancel      context.CancelFunc
	handshake   *http.Request
	clientConn  *websocket.Conn
	upstream    *relaycommon.ResponsesUpstreamSocket
	turnHandler http.Handler
	writeMu     sync.Mutex

	userID             int
	tokenID            int
	dataMaskingEnabled bool
	// captureMeta is the handshake identity every record of this session starts from.
	captureMeta trafficcapture.RecordMeta

	latestMu         sync.Mutex
	latestResponseID string
}

// NOTE: Turns run serially, so the session is idle only while waiting for the next request.
func ServeResponsesSocket(c *gin.Context, clientConn *websocket.Conn, turnHandler http.Handler) {
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	session := &responsesSocketSession{
		ctx:                ctx,
		cancel:             cancel,
		handshake:          c.Request,
		clientConn:         clientConn,
		upstream:           relaycommon.NewResponsesUpstreamSocket(),
		turnHandler:        turnHandler,
		userID:             c.GetInt("id"),
		tokenID:            c.GetInt("token_id"),
		dataMaskingEnabled: common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled),
	}
	session.captureMeta = service.NewTrafficCaptureRecordMeta(c, true)
	session.captureMeta.SessionId = session.captureMeta.RequestId
	defer session.upstream.Close()
	go session.keepConversationAlive()

	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = defaultMaxRequestBodyMB
	}
	clientConn.SetReadLimit(int64(maxMB) << 20)
	relaycommon.StartResponsesSocketHeartbeat(clientConn, ctx.Done())

	idle := time.NewTimer(responsesSocketIdleTimeout)
	defer idle.Stop()
	queue := make(chan responsesSocketRequest, responsesSocketQueueSize)
	go session.readFrames(queue)
	for {
		select {
		case request, ok := <-queue:
			if !ok || ctx.Err() != nil {
				return
			}
			idle.Stop()
			session.runTurn(request)
			session.upstream.Release()
			idle.Reset(responsesSocketIdleTimeout)
		case <-idle.C:
			frame := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "idle timeout")
			_ = clientConn.WriteControl(websocket.CloseMessage, frame, time.Now().Add(responsesSocketWriteTimeout))
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *responsesSocketSession) readFrames(queue chan<- responsesSocketRequest) {
	defer close(queue)
	defer s.cancel()
	for {
		messageType, frame, err := s.clientConn.ReadMessage()
		if err != nil {
			return
		}
		if messageType != websocket.TextMessage {
			s.rejectFrame(frame, http.StatusBadRequest, "only text frames are supported", "")
			continue
		}
		turn, body, err := relaycommon.ParseResponsesSocketCreate(frame, s.upstream)
		if err != nil {
			s.rejectFrame(frame, http.StatusBadRequest, err.Error(), "")
			continue
		}
		select {
		case queue <- responsesSocketRequest{turn: turn, body: body, frame: frame}:
		default:
			s.rejectFrame(frame, http.StatusTooManyRequests, "too many queued response.create requests", turn.StreamID)
		}
	}
}

func (s *responsesSocketSession) runTurn(request responsesSocketRequest) {
	replayBody, conversationTurn := service.BeginResponsesConversationTurnWithScope(s.userID, s.tokenID, s.dataMaskingEnabled, request.body)
	request.turn.HandshakeTokenID = s.tokenID
	request.turn.HandshakeDataMasking = s.dataMaskingEnabled
	request.turn.NewItemCount = conversationTurn.NewItemCount()
	if previousResponseID, newInput, ok := conversationTurn.Continuation(); ok {
		request.turn.Continuation = &relaycommon.ResponsesSocketContinuation{PreviousResponseID: previousResponseID, NewInput: newInput}
	}
	ctx := relaycommon.AttachResponsesSocketTurn(s.ctx, request.turn)
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, s.handshake.URL.Path, bytes.NewReader(replayBody))
	if err != nil {
		s.writeError(http.StatusInternalServerError, err.Error(), request.turn.StreamID)
		return
	}
	httpRequest.Header = s.newTurnHeader()
	httpRequest.Host = s.handshake.Host
	httpRequest.RemoteAddr = s.handshake.RemoteAddr
	httpRequest.TLS = s.handshake.TLS

	// NOTE: The turn is already attached to the request context, so the capture set here reaches the relay chain.
	request.turn.Capture = s.beginTurnCapture(request.frame)
	writer := &responsesSocketTurnWriter{session: s, turn: request.turn, conversationTurn: conversationTurn, header: http.Header{}}
	s.turnHandler.ServeHTTP(writer, httpRequest)
	writer.finish()
	if request.turn.Capture != nil {
		s.recordTurn(request.turn.Capture, writer.clientErrorStatus)
	}
	if responseID, ok := conversationTurn.Commit(); ok {
		s.setLatestResponseID(responseID)
	}
}

func (s *responsesSocketSession) beginTurnCapture(frame []byte) *relaycommon.ResponsesSocketCapture {
	setting := traffic_capture_setting.GetSetting()
	if !setting.Enabled {
		return nil
	}
	if s.dataMaskingEnabled {
		// NOTE: The replay may include earlier turns, so mask the original frame separately.
		masking, err := service.NewRelayMasking(s.tokenID, types.RelayFormatOpenAIResponses)
		if err == nil {
			frame, _, err = masking.MaskRequestBody(frame)
		}
		if err != nil {
			frame = nil
		}
	}
	session := trafficcapture.NewSession(traffic_capture_setting.GetMaxBodyBytes(), setting.CaptureUpstream)
	return &relaycommon.ResponsesSocketCapture{
		Session: session,
		Socket:  session.BeginClientSocket(s.handshake.URL, s.handshake.Header, frame),
	}
}

// recordTurn stores the record of a finished turn, once the client has received its last frame.
func (s *responsesSocketSession) recordTurn(capture *relaycommon.ResponsesSocketCapture, clientErrorStatus int) {
	if capture.Meta == nil {
		capture.Session.Discard()
		return
	}
	meta := *capture.Meta
	meta.SessionId = s.captureMeta.SessionId
	meta.Failed = meta.Failed || clientErrorStatus != 0
	capture.Socket.SetStatus(cmp.Or(clientErrorStatus, http.StatusOK))
	if !traffic_capture_setting.GetSetting().ShouldRecord(meta.UserId, meta.Failed) {
		capture.Session.Discard()
		return
	}
	enqueueTrafficCapture(capture.Session.BuildRecord(meta, capture.Client))
}

// rejectFrame answers a frame that never became a turn and records it, since no replayed request exists to carry it.
func (s *responsesSocketSession) rejectFrame(frame []byte, status int, message string, streamID string) {
	event := newResponsesSocketErrorFrame(status, message, streamID)
	writeErr := s.writeFrame(event)
	setting := traffic_capture_setting.GetSetting()
	if !setting.ShouldRecord(s.userID, true) {
		return
	}
	session := trafficcapture.NewSession(traffic_capture_setting.GetMaxBodyBytes(), false)
	if s.dataMaskingEnabled {
		frame = nil
	}
	socket := session.BeginClientSocket(s.handshake.URL, s.handshake.Header, frame)
	if writeErr == nil && !s.dataMaskingEnabled {
		socket.WriteFrame(event)
	}
	socket.SetStatus(status)
	meta := s.captureMeta
	meta.RequestId = common.NewRequestId()
	meta.ModelName = gjson.GetBytes(frame, "model").String()
	meta.Failed = true
	enqueueTrafficCapture(session.BuildRecord(meta, trafficcapture.ClientInput{}))
}

func (s *responsesSocketSession) setLatestResponseID(responseID string) {
	s.latestMu.Lock()
	defer s.latestMu.Unlock()
	s.latestResponseID = responseID
}

// NOTE: Runs beside the turn loop because a turn can outlast the cache TTL and the client may still retry from the previous response.
func (s *responsesSocketSession) keepConversationAlive() {
	ticker := time.NewTicker(service.ResponsesConversationKeepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.keepLatestResponseAlive()
		case <-s.ctx.Done():
			// NOTE: The reconnect window starts at disconnect, not at the last tick.
			s.keepLatestResponseAlive()
			return
		}
	}
}

func (s *responsesSocketSession) keepLatestResponseAlive() {
	s.latestMu.Lock()
	responseID := s.latestResponseID
	s.latestMu.Unlock()
	if responseID != "" {
		service.KeepResponsesConversationAliveWithScope(s.userID, s.tokenID, s.dataMaskingEnabled, responseID)
	}
}

// newTurnHeader reuses the handshake headers (credentials, client address) minus the ones that describe the WebSocket upgrade.
func (s *responsesSocketSession) newTurnHeader() http.Header {
	header := s.handshake.Header.Clone()
	for name := range header {
		if strings.HasPrefix(strings.ToLower(name), "sec-websocket-") {
			delete(header, name)
		}
	}
	for _, name := range []string{"Connection", "Upgrade", "Content-Length", "Content-Encoding", "Accept-Encoding"} {
		header.Del(name)
	}
	header.Set("Content-Type", "application/json")
	return header
}

func (s *responsesSocketSession) writeFrame(frame []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.clientConn.SetWriteDeadline(time.Now().Add(responsesSocketWriteTimeout))
	err := s.clientConn.WriteMessage(websocket.TextMessage, frame)
	if err != nil {
		s.cancel()
	}
	return err
}

func (s *responsesSocketSession) writeError(status int, message string, streamID string) {
	_ = s.writeFrame(newResponsesSocketErrorFrame(status, message, streamID))
}

func newResponsesSocketErrorFrame(status int, message string, streamID string) []byte {
	return relaycommon.NewResponsesSocketErrorEvent(status, newResponsesSocketErrorObject(status, message), streamID)
}

func newResponsesSocketErrorObject(status int, message string) []byte {
	errorType := "server_error"
	if status < http.StatusInternalServerError {
		errorType = "invalid_request_error"
	}
	object, _ := common.Marshal(map[string]string{"type": errorType, "message": message})
	return object
}

// responsesSocketTurnWriter receives the HTTP response of one turn and forwards it to the client as WebSocket
// frames. SSE data lines become events, an error response becomes an error event, and finish guarantees that
// the turn ends with exactly one terminal event.
type responsesSocketTurnWriter struct {
	session          *responsesSocketSession
	turn             *relaycommon.ResponsesSocketTurn
	conversationTurn *service.ResponsesConversationTurn

	header      http.Header
	status      int
	wroteHeader bool
	eventStream bool
	lines       sseDataLines
	errorBody   bytes.Buffer
	terminated  bool
	// clientErrorStatus is the status of the error frame the client received, 0 when it received none.
	clientErrorStatus int
}

func (w *responsesSocketTurnWriter) Header() http.Header {
	return w.header
}

func (w *responsesSocketTurnWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.eventStream = status < http.StatusBadRequest && strings.HasPrefix(w.header.Get("Content-Type"), "text/event-stream")
}

func (w *responsesSocketTurnWriter) Write(p []byte) (int, error) {
	if err := w.session.ctx.Err(); err != nil {
		return 0, err
	}
	w.WriteHeader(http.StatusOK)
	if !w.eventStream {
		if w.errorBody.Len() < responsesSocketMaxErrorBody {
			w.errorBody.Write(p)
		}
		return len(p), nil
	}
	w.lines.write(p, w.handlePayload)
	return len(p), nil
}

// Flush is a no-op because every complete line is forwarded as soon as it is written; gin still requires the method.
func (w *responsesSocketTurnWriter) Flush() {}

func (w *responsesSocketTurnWriter) handlePayload(payload []byte) {
	event := payload
	if !gjson.GetBytes(payload, "type").Exists() {
		// NOTE: In-stream relay errors are written as {"error": {...}} without an event type.
		if errorField := gjson.GetBytes(payload, "error"); errorField.IsObject() {
			event = relaycommon.NewResponsesSocketErrorEvent(http.StatusInternalServerError, []byte(errorField.Raw), "")
		}
	}
	w.send(w.turn.TagEvent(event))
}

func (w *responsesSocketTurnWriter) send(event []byte) {
	// NOTE: Only events the client really received count, so a failed write never re-keys the cached conversation.
	if err := w.session.writeFrame(event); err == nil {
		w.conversationTurn.Observe(event)
		w.recordClientFrame(event)
	}
	if relaycommon.IsResponsesSocketTerminalEvent(event) {
		w.terminated = true
	}
}

func (w *responsesSocketTurnWriter) recordClientFrame(event []byte) {
	if status, _, ok := relaycommon.ParseResponsesSocketErrorEvent(event); ok {
		w.clientErrorStatus = status
	}
	if w.turn.Capture != nil && !w.turn.HandshakeDataMasking {
		w.turn.Capture.Socket.WriteFrame(event)
	}
}

func (w *responsesSocketTurnWriter) finish() {
	switch {
	case w.eventStream:
		w.lines.flush(w.handlePayload)
	case w.status >= http.StatusBadRequest || w.errorBody.Len() > 0:
		status := w.status
		if status < http.StatusBadRequest {
			status = http.StatusBadGateway
		}
		errorObject := newResponsesSocketErrorObjectFromBody(status, w.errorBody.Bytes())
		w.send(relaycommon.NewResponsesSocketErrorEvent(status, errorObject, w.turn.StreamID))
	}
	if !w.terminated {
		errorObject := newResponsesSocketErrorObject(http.StatusBadGateway, "the request ended without a final response event")
		w.send(relaycommon.NewResponsesSocketErrorEvent(http.StatusBadGateway, errorObject, w.turn.StreamID))
	}
}

// newResponsesSocketErrorObjectFromBody extracts the error object from an error response body of any shape the relay produces.
func newResponsesSocketErrorObjectFromBody(status int, body []byte) []byte {
	errorField := gjson.GetBytes(body, "error")
	if errorField.IsObject() {
		return []byte(errorField.Raw)
	}
	message := errorField.String()
	if message == "" {
		message = gjson.GetBytes(body, "message").String()
	}
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		message = http.StatusText(status)
	}
	object, _ := sjson.SetBytes(newResponsesSocketErrorObject(status, ""), "message", message)
	return object
}
