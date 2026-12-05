package relay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const messageThreadBeta = "message-threads-2026-08-12"

const messageThreadStream = `event: message_start
data: {"type":"message_start","message":{"id":"msg_w1","type":"message","role":"assistant","content":[]}}

: PING

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hel"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_stop
data: {"type":"message_stop"}

`

func newThreadRequestContext(userID int, body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("anthropic-beta", messageThreadBeta)
	c.Set(string(constant.ContextKeyUserId), userID)
	return c
}

func newMessageThreadContext(t *testing.T, userID int, body string) (*gin.Context, *service.MessageThreadTurn) {
	t.Helper()
	c := newThreadRequestContext(userID, body)
	turn, apiErr := service.BeginMessageThreadTurn(c)
	require.Nil(t, apiErr)
	require.NotNil(t, turn)
	return c, turn
}

func continuedMessages(t *testing.T, userID int, previousMessageID string) []gjson.Result {
	t.Helper()
	c, _ := newMessageThreadContext(t, userID,
		`{"messages":[{"role":"user","content":"more"}],"thread":{"type":"continue","previous_message_id":"`+previousMessageID+`"}}`)
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	return gjson.GetBytes(body, "messages").Array()
}

func createThread(t *testing.T, userID int) (*gin.Context, *service.MessageThreadTurn) {
	return newMessageThreadContext(t, userID, `{"messages":[{"role":"user","content":"hi"}],"thread":{"type":"create"}}`)
}

type failingWriter struct{ gin.ResponseWriter }

func (failingWriter) Write([]byte) (int, error)       { return 0, errors.New("client is gone") }
func (failingWriter) WriteString(string) (int, error) { return 0, errors.New("client is gone") }

func TestObserveMessageThreadReplyCachesStreamedReply(t *testing.T) {
	const userID = 7410
	c, turn := createThread(t, userID)
	finish := ObserveMessageThreadReply(c, turn)
	c.Writer.Header().Set("Content-Type", "text/event-stream")

	for rest := messageThreadStream; rest != ""; {
		size := min(7, len(rest))
		_, err := c.Writer.WriteString(rest[:size])
		require.NoError(t, err)
		rest = rest[size:]
	}
	finish()
	turn.Commit()

	messages := continuedMessages(t, userID, "msg_w1")
	require.Len(t, messages, 3)
	require.JSONEq(t, `{"role":"assistant","content":[{"type":"text","text":"hello"}]}`, messages[1].Raw)
}

func TestObserveMessageThreadReplyCachesNonStreamingReply(t *testing.T) {
	const userID = 7411
	c, turn := createThread(t, userID)
	finish := ObserveMessageThreadReply(c, turn)

	c.JSON(http.StatusOK, gin.H{"type": "message", "id": "msg_w2", "role": "assistant", "content": []gin.H{{"type": "text", "text": "plain"}}})
	finish()
	turn.Commit()

	messages := continuedMessages(t, userID, "msg_w2")
	require.Len(t, messages, 3)
	require.Equal(t, "plain", messages[1].Get("content.0.text").String())
}

func TestObserveMessageThreadReplyIgnoresErrorResponse(t *testing.T) {
	const userID = 7412
	c, turn := createThread(t, userID)
	finish := ObserveMessageThreadReply(c, turn)

	c.JSON(http.StatusBadRequest, gin.H{"type": "message", "id": "msg_w3", "role": "assistant", "content": []gin.H{{"type": "text", "text": "x"}}})
	finish()
	turn.Commit()

	require.Len(t, continuedMessages(t, userID, "msg_w3"), 1, "an unknown thread keeps only the new messages")
}

func TestObserveMessageThreadReplyIgnoresBytesTheClientNeverGot(t *testing.T) {
	const userID = 7413
	c, turn := createThread(t, userID)
	c.Writer = failingWriter{c.Writer}
	finish := ObserveMessageThreadReply(c, turn)
	c.Writer.Header().Set("Content-Type", "text/event-stream")

	_, err := c.Writer.WriteString(messageThreadStream)
	require.Error(t, err)
	finish()
	turn.Commit()

	require.Len(t, continuedMessages(t, userID, "msg_w1"), 1)
}

func TestObserveMessageThreadReplyRestoresWriter(t *testing.T) {
	c, turn := createThread(t, 7414)
	original := c.Writer

	finish := ObserveMessageThreadReply(c, turn)
	require.NotSame(t, original, c.Writer)
	finish()

	require.Same(t, original, c.Writer)
}

func TestObserveMessageThreadReplyHandlesUnterminatedLastLine(t *testing.T) {
	const userID = 7415
	c, turn := createThread(t, userID)
	finish := ObserveMessageThreadReply(c, turn)
	c.Writer.Header().Set("Content-Type", "text/event-stream")

	_, err := c.Writer.WriteString(strings.TrimSuffix(messageThreadStream, "\n\n"))
	require.NoError(t, err)
	finish()
	turn.Commit()

	require.Len(t, continuedMessages(t, userID, "msg_w1"), 3)
}
