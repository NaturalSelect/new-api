package middleware

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/traffic_capture_setting"

	"github.com/gin-gonic/gin"
)

// captureWriter mirrors every byte written to the client into buf. Only Write and
// WriteString are overridden; Size, Status, Flush and the rest come from the embedded
// writer, so stream keep-alive checks and SSE flushing behave exactly as before.
type captureWriter struct {
	gin.ResponseWriter
	buf *trafficcapture.BoundedBuffer
}

func (w *captureWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	if n > 0 {
		_, _ = w.buf.Write(data[:n])
	}
	return n, err
}

func (w *captureWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	if n > 0 {
		_, _ = w.buf.Write([]byte(s[:n]))
	}
	return n, err
}

// enqueueTrafficCapture is a variable so tests can observe records without a database writer.
var enqueueTrafficCapture = service.EnqueueTrafficCapture

// TrafficCapture records the client-facing request and response of relay routes, and exposes
// a session through the context so the upstream layer can add its own attempts. It must be
// registered inside BodyStorageCleanup: the request body is read after c.Next() returns.
func TrafficCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		setting := traffic_capture_setting.GetSetting()
		if !setting.Enabled || c.IsWebsocket() {
			c.Next()
			return
		}

		socketCapture := responsesSocketTurnCapture(c)
		var session *trafficcapture.Session
		if socketCapture != nil {
			session = socketCapture.Session
		} else {
			session = trafficcapture.NewSession(traffic_capture_setting.GetMaxBodyBytes(), setting.CaptureUpstream)
		}
		common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)
		originalWriter := c.Writer
		c.Writer = &captureWriter{ResponseWriter: originalWriter, buf: session.ClientResponseBuffer()}

		c.Next()

		c.Writer = originalWriter
		if common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled) {
			session.Discard()
			return
		}
		failed := !relaySucceeded(c)
		meta := service.NewTrafficCaptureRecordMeta(c, failed)
		client := newClientInput(c, session)
		if socketCapture != nil {
			socketCapture.Meta, socketCapture.Client = &meta, client
			return
		}
		if !setting.ShouldRecord(meta.UserId, failed) {
			session.Discard()
			return
		}
		enqueueTrafficCapture(session.BuildRecord(meta, client))
	}
}

// TrafficCaptureSocketHandshake records a Responses WebSocket handshake the gateway refused.
// NOTE: An accepted session records itself turn by turn, so a handshake that was upgraded is discarded.
func TrafficCaptureSocketHandshake() gin.HandlerFunc {
	return func(c *gin.Context) {
		setting := traffic_capture_setting.GetSetting()
		if !setting.Enabled {
			c.Next()
			return
		}

		session := trafficcapture.NewSession(traffic_capture_setting.GetMaxBodyBytes(), false)
		originalWriter := c.Writer
		c.Writer = &captureWriter{ResponseWriter: originalWriter, buf: session.ClientResponseBuffer()}

		c.Next()

		c.Writer = originalWriter
		// NOTE: A hijacked connection keeps gin's default 200, so only a refused handshake reaches 400 or above.
		if c.Writer.Status() < http.StatusBadRequest {
			session.Discard()
			return
		}
		meta := service.NewTrafficCaptureRecordMeta(c, true)
		if !setting.ShouldRecord(meta.UserId, true) {
			session.Discard()
			return
		}
		enqueueTrafficCapture(session.BuildRecord(meta, newClientInput(c, session)))
	}
}

func responsesSocketTurnCapture(c *gin.Context) *relaycommon.ResponsesSocketCapture {
	turn := relaycommon.GetResponsesSocketTurn(c.Request.Context())
	if turn == nil {
		return nil
	}
	return turn.Capture
}

func newClientInput(c *gin.Context, session *trafficcapture.Session) trafficcapture.ClientInput {
	return trafficcapture.ClientInput{
		Method:          c.Request.Method,
		Url:             trafficcapture.MaskURL(c.Request.URL),
		RequestHeaders:  trafficcapture.MaskHeaders(c.Request.Header),
		RequestBody:     captureClientRequestBody(c, session.MaxBodyBytes()),
		Status:          c.Writer.Status(),
		ResponseHeaders: trafficcapture.MaskHeaders(c.Writer.Header()),
	}
}

// captureClientRequestBody reads at most limit bytes from the cached request body, so a
// large upload is never pulled into memory just to be truncated.
func captureClientRequestBody(c *gin.Context, limit int64) trafficcapture.CapturedBody {
	empty := trafficcapture.CapturedBody{Encoding: trafficcapture.EncodingText}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return empty
	}
	if _, err := storage.Seek(0, io.SeekStart); err != nil {
		return empty
	}
	return trafficcapture.ReadBody(storage, storage.Size(), limit)
}
