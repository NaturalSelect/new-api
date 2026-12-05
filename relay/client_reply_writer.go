package relay

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// NOTE: A reply larger than this could not be cached anyway, so it is not worth holding in memory.
const clientReplyMaxBufferedBody = 16 << 20

// clientReplyObserver takes the payloads of a reply: one per SSE data line, or the whole body of a reply that is not streamed.
type clientReplyObserver interface {
	Observe(payload []byte)
}

// clientReplyWriter shows an observer every response payload that was really written to the client.
type clientReplyWriter struct {
	gin.ResponseWriter
	observer     clientReplyObserver
	lines        sseDataLines
	body         bytes.Buffer
	bodyTooLarge bool
}

// ObserveClientReply feeds the observer with the response the client receives until finish is called.
func ObserveClientReply(c *gin.Context, observer clientReplyObserver) (finish func()) {
	original := c.Writer
	writer := &clientReplyWriter{ResponseWriter: original, observer: observer}
	c.Writer = writer
	return func() {
		c.Writer = original
		writer.finish()
	}
}

func (w *clientReplyWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.observe(data[:n])
	return n, err
}

func (w *clientReplyWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	w.observe([]byte(s[:n]))
	return n, err
}

func (w *clientReplyWriter) observe(written []byte) {
	if len(written) == 0 || w.Status() >= http.StatusBadRequest {
		return
	}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		w.lines.write(written, w.observer.Observe)
		return
	}
	if w.body.Len()+len(written) > clientReplyMaxBufferedBody {
		w.bodyTooLarge = true
		return
	}
	w.body.Write(written)
}

func (w *clientReplyWriter) finish() {
	w.lines.flush(w.observer.Observe)
	if w.body.Len() > 0 && !w.bodyTooLarge {
		w.observer.Observe(w.body.Bytes())
	}
}
