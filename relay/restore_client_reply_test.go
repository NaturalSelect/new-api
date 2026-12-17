package relay

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func initTestRelayMasking(t *testing.T, format types.RelayFormat) *service.RelayMasking {
	t.Helper()
	root := make([]byte, 32)
	_, err := rand.Read(root)
	require.NoError(t, err)
	service.SetDataMaskingRootForTest(root)
	t.Cleanup(func() { service.SetDataMaskingRootForTest(nil) })

	rm, err := service.NewRelayMasking(77, format)
	require.NoError(t, err)
	return rm
}

func TestRestoreClientReply_NonStreamJSONAndError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rm := initTestRelayMasking(t, types.RelayFormatOpenAI)

	tokPhone, _, err := rm.Masker.MaskText("13800138000")
	require.NoError(t, err)

	// 1. Success JSON removes Content-Length and restores
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	finish := RestoreClientReply(c, rm)
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", "999")
	c.Writer.WriteHeader(http.StatusOK)
	_, err = c.Writer.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi ` + tokPhone + `"}}]}`))
	require.NoError(t, err)
	require.NoError(t, finish())
	require.Empty(t, w.Header().Get("Content-Length"))
	require.Contains(t, w.Body.String(), "hi 13800138000")
	require.NotContains(t, w.Body.String(), tokPhone)

	// 2. Error JSON restores error.message
	wErr := httptest.NewRecorder()
	cErr, _ := gin.CreateTestContext(wErr)
	finishErr := RestoreClientReply(cErr, rm)
	cErr.Writer.Header().Set("Content-Type", "application/json")
	cErr.Writer.WriteHeader(http.StatusBadRequest)
	_, err = cErr.Writer.Write([]byte(`{"error":{"message":"bad phone ` + tokPhone + `"}}`))
	require.NoError(t, err)
	require.NoError(t, finishErr())
	require.Contains(t, wErr.Body.String(), "bad phone 13800138000")
}

func TestRestoreClientReply_OpenAISSEByteByByteAndInterleavedTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rm := initTestRelayMasking(t, types.RelayFormatOpenAI)

	tokPhone, _, err := rm.Masker.MaskText("13800138000")
	require.NoError(t, err)
	tokIP, _, err := rm.Masker.MaskText("10.20.30.40")
	require.NoError(t, err)

	splitAt := 10
	sseStream := strings.Join([]string{
		": keepalive\n\n",
		`data: {"choices":[{"index":0,"delta":{"content":"call ` + tokPhone[:splitAt] + `"}}]}`, "\n\n",
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c0","function":{"name":"f0","arguments":"{\"p\":\"` + tokPhone[:8] + `"}}]}}]}`, "\n\n",
		`data: {"choices":[{"index":0,"delta":{"content":"` + tokPhone[splitAt:] + ` ok"}}]}`, "\n\n",
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"c1","function":{"name":"f1","arguments":"{\"ip\":\"` + tokIP + `\"}"}}]}}]}`, "\n\n",
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"` + tokPhone[8:] + `\"}"}}]},"finish_reason":"tool_calls"}]}`, "\n\n",
		"data: [DONE]\n\n",
	}, "")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	finish := RestoreClientReply(c, rm)
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.WriteHeader(http.StatusOK)

	// Feed 1 byte at a time!
	for i := 0; i < len(sseStream); i++ {
		_, err := c.Writer.Write([]byte{sseStream[i]})
		require.NoError(t, err)
	}
	require.NoError(t, finish())

	out := w.Body.String()
	require.Contains(t, out, ": keepalive\n\n")
	require.Contains(t, out, `"content":"call "`)
	require.Contains(t, out, `"content":"13800138000 ok"`)
	require.Contains(t, out, `\"p\":\"13800138000\"`)
	require.Contains(t, out, `\"ip\":\"10.20.30.40\"`)
	require.Contains(t, out, "data: [DONE]\n\n")
	require.NotContains(t, out, tokPhone)
	require.NotContains(t, out, tokIP)
}

func TestRestoreClientReply_ClaudeAndResponsesSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Claude SSE
	rmClaude := initTestRelayMasking(t, types.RelayFormatClaude)
	tokPhone, _, err := rmClaude.Masker.MaskText("13800138000")
	require.NoError(t, err)

	claudeSSE := "" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi " + tokPhone[:12] + "\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"" + tokPhone[12:] + "!\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"phone\\\":\\\"" + tokPhone[:9] + "\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"" + tokPhone[9:] + "\\\"}\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n"

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	finish := RestoreClientReply(c, rmClaude)
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	_, err = c.Writer.Write([]byte(claudeSSE))
	require.NoError(t, err)
	require.NoError(t, finish())

	out := w.Body.String()
	require.Contains(t, out, `"text":"hi "`)
	require.Contains(t, out, `"text":"13800138000!"`)
	require.Contains(t, out, `\"phone\":\"13800138000\"`)
	require.NotContains(t, out, tokPhone)

	// Responses SSE
	rmResp := initTestRelayMasking(t, types.RelayFormatOpenAIResponses)
	tokResp, _, err := rmResp.Masker.MaskText("13800138000")
	require.NoError(t, err)

	respSSE := "" +
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"it1\",\"output_index\":0,\"content_index\":0,\"delta\":\"ok " + tokResp[:10] + "\"}\n\n" +
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"it1\",\"output_index\":0,\"content_index\":0,\"delta\":\"" + tokResp[10:] + "\"}\n\n" +
		"event: response.output_text.done\ndata: {\"type\":\"response.output_text.done\",\"item_id\":\"it1\",\"output_index\":0,\"content_index\":0,\"text\":\"ok " + tokResp + "\"}\n\n" +
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok " + tokResp + "\"}]}]}}\n\n"

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	finish2 := RestoreClientReply(c2, rmResp)
	c2.Writer.Header().Set("Content-Type", "text/event-stream")
	_, err = c2.Writer.Write([]byte(respSSE))
	require.NoError(t, err)
	require.NoError(t, finish2())

	out2 := w2.Body.String()
	require.Contains(t, out2, "ok 13800138000")
	require.NotContains(t, out2, tokResp)
}
