package trafficcapture

import (
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// RecordMeta is the request-level identity filled in by the caller after the request ends.
type RecordMeta struct {
	RequestId string
	NodeName  string
	UserId    int
	TokenId   int
	ModelName string
	Group     string
	ClientIp  string
	Failed    bool
	SessionId string
}

// ClientInput is the client-facing half of a request. The response body is not part of it
// because the Session already captured those bytes while they were being written.
type ClientInput struct {
	MetadataOnly    bool
	Method          string
	Url             string
	RequestHeaders  map[string][]string
	RequestBody     CapturedBody
	Status          int
	ResponseHeaders map[string][]string
}

// Session collects the capture state of one request: the client response bytes and one
// recorder per upstream attempt. It is released by exactly one of BuildRecord or Discard.
type Session struct {
	start           time.Time
	maxBodyBytes    int64
	captureUpstream bool
	clientResponse  *BoundedBuffer

	mu           sync.Mutex
	attempts     []*UpstreamRecorder
	clientSocket *ClientSocketRecorder
}

func NewSession(maxBodyBytes int64, captureUpstream bool) *Session {
	start := time.Now()
	return &Session{
		start:           start,
		maxBodyBytes:    maxBodyBytes,
		captureUpstream: captureUpstream,
		clientResponse:  NewBoundedBuffer(start, maxBodyBytes),
	}
}

func (s *Session) MaxBodyBytes() int64 {
	return s.maxBodyBytes
}

func (s *Session) ClientResponseBuffer() *BoundedBuffer {
	return s.clientResponse
}

// BeginUpstream must be called before the request is sent, because it wraps req.Body to
// observe what the transport actually uploads. Returns nil when upstream capture is off;
// every UpstreamRecorder method tolerates a nil receiver.
func (s *Session) BeginUpstream(req *http.Request, retryIndex, channelId, channelType int) *UpstreamRecorder {
	if s == nil || !s.captureUpstream {
		return nil
	}
	recorder := s.newUpstreamRecorder(req.Method, MaskURL(req.URL), req.Header, retryIndex, channelId, channelType)
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = TeeReadCloser(req.Body, recorder.reqBody)
	}
	return recorder
}

func (s *Session) BeginUpstreamExchange(method, rawURL string, reqHeaders http.Header, retryIndex, channelId, channelType int) *UpstreamRecorder {
	if s == nil || !s.captureUpstream {
		return nil
	}
	return s.newUpstreamRecorder(method, MaskRawURL(rawURL), reqHeaders, retryIndex, channelId, channelType)
}

// BeginClientSocket starts the record of a client WebSocket exchange; frame is the one the client sent.
func (s *Session) BeginClientSocket(u *url.URL, header http.Header, frame []byte) *ClientSocketRecorder {
	recorder := &ClientSocketRecorder{
		url:        MaskURL(u),
		reqHeaders: MaskHeaders(header),
		reqBody:    NewBoundedBuffer(s.start, s.maxBodyBytes),
		respBody:   NewBoundedBuffer(s.start, s.maxBodyBytes),
	}
	recorder.reqBody.WriteFrame(frame)
	s.mu.Lock()
	s.clientSocket = recorder
	s.mu.Unlock()
	return recorder
}

func (s *Session) newUpstreamRecorder(method, maskedURL string, reqHeaders http.Header, retryIndex, channelId, channelType int) *UpstreamRecorder {
	recorder := &UpstreamRecorder{
		session:     s,
		retryIndex:  retryIndex,
		channelId:   channelId,
		channelType: channelType,
		method:      method,
		url:         maskedURL,
		reqHeaders:  MaskHeaders(reqHeaders),
		reqBody:     NewBoundedBuffer(s.start, s.maxBodyBytes),
		respBody:    NewBoundedBuffer(s.start, s.maxBodyBytes),
	}
	s.mu.Lock()
	s.attempts = append(s.attempts, recorder)
	s.mu.Unlock()
	return recorder
}

// BuildRecord snapshots everything captured so far and releases the session's buffers.
func (s *Session) BuildRecord(meta RecordMeta, client ClientInput) Record {
	s.mu.Lock()
	attempts := s.attempts
	s.attempts = nil
	clientSocket := s.clientSocket
	s.clientSocket = nil
	s.mu.Unlock()

	if client.MetadataOnly {
		client.RequestBody = CapturedBody{Encoding: EncodingText}
	}

	rec := Record{
		Version:     RecordVersion,
		RequestId:   meta.RequestId,
		NodeName:    meta.NodeName,
		StartedAtMs: s.start.UnixMilli(),
		DurationMs:  time.Since(s.start).Milliseconds(),
		UserId:      meta.UserId,
		TokenId:     meta.TokenId,
		ModelName:   meta.ModelName,
		Group:       meta.Group,
		ClientIp:    meta.ClientIp,
		Failed:      meta.Failed,
		SessionId:   meta.SessionId,
		Client: Exchange{
			Method:          client.Method,
			Url:             client.Url,
			RequestHeaders:  client.RequestHeaders,
			RequestBody:     client.RequestBody,
			Status:          client.Status,
			ResponseHeaders: client.ResponseHeaders,
			ResponseBody:    s.clientResponse.snapshot(client.MetadataOnly),
		},
		Upstream: make([]UpstreamAttempt, 0, len(attempts)),
	}
	for _, attempt := range attempts {
		rec.Upstream = append(rec.Upstream, attempt.snapshot(client.MetadataOnly))
		attempt.release()
	}
	if clientSocket != nil {
		exchange := clientSocket.snapshot(client.MetadataOnly)
		rec.ClientSocket = &exchange
		clientSocket.release()
	}
	s.clientResponse.Release()
	return rec
}

// Discard frees the session without producing a record.
func (s *Session) Discard() {
	s.mu.Lock()
	attempts := s.attempts
	s.attempts = nil
	clientSocket := s.clientSocket
	s.clientSocket = nil
	s.mu.Unlock()
	for _, attempt := range attempts {
		attempt.release()
	}
	if clientSocket != nil {
		clientSocket.release()
	}
	s.clientResponse.Release()
}

// UpstreamRecorder captures one attempt against an upstream provider.
type UpstreamRecorder struct {
	session     *Session
	retryIndex  int
	channelId   int
	channelType int
	method      string
	url         string
	reqHeaders  map[string][]string
	reqBody     *BoundedBuffer
	respBody    *BoundedBuffer

	mu          sync.Mutex
	status      int
	respHeaders map[string][]string
	errText     string
}

// Finish records the outcome of client.Do and wraps resp.Body so the bytes the handler
// reads are captured. It must be called before resp is handed to anyone else.
func (u *UpstreamRecorder) Finish(resp *http.Response, err error) {
	if u == nil {
		return
	}
	u.mu.Lock()
	if err != nil {
		u.errText = err.Error()
	}
	if resp != nil {
		u.status = resp.StatusCode
		u.respHeaders = MaskHeaders(resp.Header)
	}
	u.mu.Unlock()
	if resp != nil && resp.Body != nil {
		resp.Body = TeeReadCloser(resp.Body, u.respBody)
	}
}

func (u *UpstreamRecorder) WriteRequest(p []byte) {
	if u == nil || len(p) == 0 {
		return
	}
	_, _ = u.reqBody.Write(p)
}

func (u *UpstreamRecorder) WriteResponse(p []byte) {
	if u == nil || len(p) == 0 {
		return
	}
	_, _ = u.respBody.Write(p)
}

func (u *UpstreamRecorder) WriteResponseFrame(frame []byte) {
	if u == nil {
		return
	}
	u.respBody.WriteFrame(frame)
}

func (u *UpstreamRecorder) CopyResponseBody(r io.Reader) {
	if u == nil || r == nil {
		return
	}
	limit := u.session.maxBodyBytes
	if limit < 0 {
		limit = 0
	}
	// NOTE: Reading one byte past the limit marks truncation without loading an unbounded body.
	_, _ = io.Copy(u.respBody, io.LimitReader(r, limit+1))
}

func (u *UpstreamRecorder) SetStatus(status int) {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.status = status
	u.mu.Unlock()
}

func (u *UpstreamRecorder) SetResponseHeaders(headers http.Header) {
	if u == nil || headers == nil {
		return
	}
	u.mu.Lock()
	u.respHeaders = MaskHeaders(headers)
	u.mu.Unlock()
}

func (u *UpstreamRecorder) SetError(err error) {
	if u == nil || err == nil {
		return
	}
	u.mu.Lock()
	u.errText = err.Error()
	u.mu.Unlock()
}

func (u *UpstreamRecorder) snapshot(metadataOnly bool) UpstreamAttempt {
	u.mu.Lock()
	defer u.mu.Unlock()
	errText := u.errText
	if metadataOnly {
		errText = ""
	}
	return UpstreamAttempt{
		RetryIndex:  u.retryIndex,
		ChannelId:   u.channelId,
		ChannelType: u.channelType,
		Error:       errText,
		Exchange: Exchange{
			Method:          u.method,
			Url:             u.url,
			RequestHeaders:  u.reqHeaders,
			RequestBody:     u.reqBody.snapshot(metadataOnly),
			Status:          u.status,
			ResponseHeaders: u.respHeaders,
			ResponseBody:    u.respBody.snapshot(metadataOnly),
		},
	}
}

func (u *UpstreamRecorder) release() {
	u.reqBody.Release()
	u.respBody.Release()
}

// ClientSocketRecorder captures the frames of one client WebSocket exchange: the frame the
// client sent and the frames it received back.
type ClientSocketRecorder struct {
	url        string
	reqHeaders map[string][]string
	reqBody    *BoundedBuffer
	respBody   *BoundedBuffer

	mu     sync.Mutex
	status int
}

func (r *ClientSocketRecorder) WriteFrame(frame []byte) {
	r.respBody.WriteFrame(frame)
}

func (r *ClientSocketRecorder) SetStatus(status int) {
	r.mu.Lock()
	r.status = status
	r.mu.Unlock()
}

func (r *ClientSocketRecorder) snapshot(metadataOnly bool) Exchange {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Exchange{
		Method:         MethodWebSocket,
		Url:            r.url,
		RequestHeaders: r.reqHeaders,
		RequestBody:    r.reqBody.snapshot(metadataOnly),
		Status:         r.status,
		ResponseBody:   r.respBody.snapshot(metadataOnly),
	}
}

func (r *ClientSocketRecorder) release() {
	r.reqBody.Release()
	r.respBody.Release()
}
