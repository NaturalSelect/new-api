package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newMediaOutputContext() (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "test-audio"},
	}
	info.ChannelSetting.ForceFormat = true
	info.IsFirstThinkingContent = true
	return c, recorder, info
}

func TestOpenaiHandlerForcedFormatPreservesAudio(t *testing.T) {
	c, rec, info := newMediaOutputContext()
	const audio = `{"id":"aud_1","data":"QUJD","transcript":"hello","expires_at":123,"extra":false}`
	body := `{"choices":[{"message":{"role":"assistant","content":null,"audio":` + audio + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`
	usage, apiErr := OpenaiHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))})
	require.Nil(t, apiErr)
	require.Equal(t, 3, usage.TotalTokens)
	var got dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Choices, 1)
	require.JSONEq(t, audio, string(got.Choices[0].Message.Audio))
}

func mediaOutputChunks(t *testing.T, body string) []dto.ChatCompletionsStreamResponse {
	t.Helper()
	var chunks []dto.ChatCompletionsStreamResponse
	for _, line := range strings.Split(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
		chunks = append(chunks, chunk)
	}
	return chunks
}

func TestOaiStreamHandlerKeepsFinalAudioDeltaWithUsage(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	for _, audio := range []string{`{"data":"QUJD"}`, `{"expires_at":123}`, `null`} {
		t.Run(audio, func(t *testing.T) {
			c, rec, info := newMediaOutputContext()
			info.IsStream = true
			info.ShouldIncludeUsage = false
			body := `data: {"choices":[{"delta":{"audio":` + audio + `}}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}` + "\n\ndata: [DONE]\n\n"
			usage, apiErr := OaiStreamHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))})
			require.Nil(t, apiErr)
			require.Equal(t, 5, usage.TotalTokens)
			require.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			chunks := mediaOutputChunks(t, rec.Body.String())
			if audio == "null" {
				require.Empty(t, chunks)
				return
			}
			require.Len(t, chunks, 1)
			require.JSONEq(t, audio, string(chunks[0].Choices[0].Delta.Audio))
		})
	}
}

func TestSendStreamDataThoughtMarkersKeepMediaOnce(t *testing.T) {
	const audio = `{"data":"QUJD"}`
	const image = `![image](data:image/png;base64,AAAA)`
	for _, tc := range []struct {
		name    string
		initial string
		delta   string
		visible string
	}{
		{"audio after thought", `{"reasoning":"plan"}`, `{"audio":` + audio + `}`, ""},
		{"mixed first chunk", "", `{"reasoning_content":"plan","content":"` + image + `","audio":` + audio + `}`, image},
		{"mixed later chunk", `{"reasoning_content":"pl"}`, `{"reasoning":"an","content":"` + image + `","audio":` + audio + `}`, image},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, info := newMediaOutputContext()
			if tc.initial != "" {
				require.NoError(t, sendStreamData(c, info, `{"choices":[{"delta":`+tc.initial+`}]}`, true, true))
			}
			data := `{"choices":[{"delta":` + tc.delta + `,"finish_reason":"stop"}],"usage":{"total_tokens":5}}`
			require.NoError(t, sendStreamData(c, info, data, true, true))
			chunks := mediaOutputChunks(t, rec.Body.String())
			require.GreaterOrEqual(t, len(chunks), 2)
			var text string
			for _, chunk := range chunks[:len(chunks)-1] {
				require.Nil(t, chunk.Usage)
				require.Nil(t, chunk.Choices[0].FinishReason)
				require.Empty(t, chunk.Choices[0].Delta.Audio)
				text += chunk.Choices[0].Delta.GetContentString()
			}
			require.Equal(t, "<think>\nplan\n</think>\n", text)
			last := chunks[len(chunks)-1]
			require.Equal(t, 5, last.Usage.TotalTokens)
			require.Equal(t, "stop", *last.Choices[0].FinishReason)
			require.Empty(t, last.Choices[0].Delta.GetReasoningContent())
			require.Equal(t, tc.visible, last.Choices[0].Delta.GetContentString())
			require.JSONEq(t, audio, string(last.Choices[0].Delta.Audio))
		})
	}
}
