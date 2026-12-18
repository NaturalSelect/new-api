package middleware

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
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
	if n > 0 && w.buf != nil {
		_, _ = w.buf.Write(data[:n])
	}
	return n, err
}

func (w *captureWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	if n > 0 && w.buf != nil {
		_, _ = w.buf.Write([]byte(s[:n]))
	}
	return n, err
}

// NOTE: Move the tap inside the restore writer so even split SSE placeholders are captured before restoration.
func CaptureMaskedTraffic(c *gin.Context) {
	outer, ok := common.GetContextKeyType[*captureWriter](c, constant.ContextKeyTrafficCaptureWriter)
	if !ok {
		return
	}
	c.Writer = &captureWriter{ResponseWriter: c.Writer, buf: outer.buf}
	outer.buf = nil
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

		turn := relaycommon.GetResponsesSocketTurn(c.Request.Context())
		var session *trafficcapture.Session
		if turn != nil && turn.Capture != nil {
			session = turn.Capture.Session
		} else {
			session = trafficcapture.NewSession(traffic_capture_setting.GetMaxBodyBytes(), setting.CaptureUpstream)
		}
		common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)
		originalWriter := c.Writer
		writer := &captureWriter{ResponseWriter: originalWriter, buf: session.ClientResponseBuffer()}
		common.SetContextKey(c, constant.ContextKeyTrafficCaptureWriter, writer)
		c.Writer = writer

		c.Next()

		c.Writer = originalWriter
		protected := common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled) ||
			(turn != nil && turn.HandshakeDataMasking) ||
			(c.FullPath() == "/pg/chat/completions" && operation_setting.IsPlaygroundDataMaskingEnabled())
		// NOTE: The original writer still has its buffer if masking never succeeded.
		metadataOnly := protected && writer.buf != nil
		failed := !relaySucceeded(c)
		meta := service.NewTrafficCaptureRecordMeta(c, failed)
		if turn != nil && turn.Capture != nil {
			turn.Capture.Meta = &meta
			turn.Capture.Client = newClientInput(c, session, metadataOnly)
			return
		}
		if !setting.ShouldRecord(meta.UserId, failed) {
			session.Discard()
			return
		}
		// NOTE: Mask the capture only. Substituting placeholders in a tool URL or query changes its result.
		maskToolBodies := false
		if path := constant.DeepSeekToolPath(meta.ModelName); path != "" && path == c.FullPath() {
			enabled, err := service.ResolveDataMaskingSetting(c)
			metadataOnly = err != nil
			maskToolBodies = !metadataOnly && (protected || enabled)
		}
		record := session.BuildRecord(meta, newClientInput(c, session, metadataOnly))
		if maskToolBodies {
			service.MaskDeepSeekToolCapture(&record, session.MaxBodyBytes())
		}
		enqueueTrafficCapture(record)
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
		metadataOnly := common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled)
		enqueueTrafficCapture(session.BuildRecord(meta, newClientInput(c, session, metadataOnly)))
	}
}

func newClientInput(c *gin.Context, session *trafficcapture.Session, metadataOnly bool) trafficcapture.ClientInput {
	client := trafficcapture.ClientInput{
		MetadataOnly:    metadataOnly,
		Method:          c.Request.Method,
		Url:             trafficcapture.MaskURL(c.Request.URL),
		RequestHeaders:  trafficcapture.MaskHeaders(c.Request.Header),
		Status:          c.Writer.Status(),
		ResponseHeaders: trafficcapture.MaskHeaders(c.Writer.Header()),
	}
	if !metadataOnly {
		client.RequestBody = captureClientRequestBody(c, session.MaxBodyBytes())
	}
	return client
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
