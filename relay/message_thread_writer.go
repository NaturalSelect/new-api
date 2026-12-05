package relay

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// NOTE: A reply larger than this could not be cached anyway, so it is not worth holding in memory.
const messageThreadMaxBufferedBody = 16 << 20

// messageThreadWriter shows a thread turn every response payload that was really written to the client.
type messageThreadWriter struct {
	gin.ResponseWriter
	turn         *service.MessageThreadTurn
	lines        sseDataLines
	body         bytes.Buffer
	bodyTooLarge bool
}

// ObserveMessageThreadReply feeds the turn with the response the client receives until finish is called.
func ObserveMessageThreadReply(c *gin.Context, turn *service.MessageThreadTurn) (finish func()) {
	original := c.Writer
	writer := &messageThreadWriter{ResponseWriter: original, turn: turn}
	c.Writer = writer
	return func() {
		c.Writer = original
		writer.finish()
	}
}

func (w *messageThreadWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.observe(data[:n])
	return n, err
}

func (w *messageThreadWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	w.observe([]byte(s[:n]))
	return n, err
}

func (w *messageThreadWriter) observe(written []byte) {
	if len(written) == 0 || w.Status() >= http.StatusBadRequest {
		return
	}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		w.lines.write(written, w.turn.Observe)
		return
	}
	if w.body.Len()+len(written) > messageThreadMaxBufferedBody {
		w.bodyTooLarge = true
		return
	}
	w.body.Write(written)
}

func (w *messageThreadWriter) finish() {
	w.lines.flush(w.turn.Observe)
	if w.body.Len() > 0 && !w.bodyTooLarge {
		w.turn.Observe(w.body.Bytes())
	}
}
