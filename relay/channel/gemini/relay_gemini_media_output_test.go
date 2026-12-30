package gemini

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func setMediaStreamTimeout(t *testing.T) {
	t.Helper()
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
}

func mixedGeminiOutput() dto.GeminiChatResponse {
	return dto.GeminiChatResponse{
		Candidates: textCandidate("STOP",
			dto.GeminiPart{Thought: true, Text: "first"},
			dto.GeminiPart{Thought: true, Text: "second"},
			dto.GeminiPart{Text: "before"},
			signedImage("SIGI"),
			dto.GeminiPart{Text: "after"},
		),
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 2, CandidatesTokenCount: 3, TotalTokenCount: 5},
	}
}

func TestGeminiChatMixedMediaOutput(t *testing.T) {
	setMediaStreamTimeout(t)
	const want = "before\n![image](data:image/png;base64,AAAA)\nafter"
	c, rec := newResponsesTestContext()
	info := newResponsesTestInfo(nil)
	info.RelayFormat = types.RelayFormatOpenAI
	usage, apiErr := GeminiChatHandler(c, info, geminiResponsesHTTPResponse(t, mixedGeminiOutput()))
	require.Nil(t, apiErr)
	require.Equal(t, 5, usage.TotalTokens)
	var full dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &full))
	require.Len(t, full.Choices, 1)
	require.Equal(t, want, full.Choices[0].Message.Content)
	require.Equal(t, "first\nsecond", full.Choices[0].Message.GetReasoningContent())
	require.Equal(t, "stop", full.Choices[0].FinishReason)

	c, rec = newResponsesTestContext()
	info.IsStream = true
	info.ShouldIncludeUsage = true
	usage, apiErr = GeminiChatStreamHandler(c, info, geminiResponsesStreamHTTPResponse(t, mixedGeminiOutput()))
	require.Nil(t, apiErr)
	require.Equal(t, 5, usage.TotalTokens)
	var text, thoughts, finish string
	var finalUsage *dto.Usage
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
		for _, choice := range chunk.Choices {
			text += choice.Delta.GetContentString()
			thoughts += choice.Delta.GetReasoningContent()
			if choice.FinishReason != nil {
				finish += *choice.FinishReason
			}
		}
		if chunk.Usage != nil {
			finalUsage = chunk.Usage
		}
	}
	require.Equal(t, want, text)
	require.Equal(t, "first\nsecond", thoughts)
	require.Equal(t, "stop", finish)
	require.NotNil(t, finalUsage)
	require.Equal(t, 5, finalUsage.TotalTokens)
	require.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
}

func TestGeminiResponsesMixedMediaOutput(t *testing.T) {
	setMediaStreamTimeout(t)
	const want = "before\n![image](data:image/png;base64,AAAA)after"
	c, rec := newResponsesTestContext()
	info := newResponsesTestInfo(nil)
	_, apiErr := GeminiResponsesHandler(c, info, geminiResponsesHTTPResponse(t, mixedGeminiOutput()))
	require.Nil(t, apiErr)
	var full struct {
		Output []map[string]any `json:"output"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &full))
	require.Equal(t, []string{"reasoning", "message"}, itemTypes(full.Output))
	require.Equal(t, want, messageText(full.Output[1]))

	c, rec = newResponsesTestContext()
	info.IsStream = true
	_, apiErr = GeminiResponsesStreamHandler(c, info, geminiResponsesStreamHTTPResponse(t, mixedGeminiOutput()))
	require.Nil(t, apiErr)
	events := parseResponsesSSE(t, rec.Body.String())
	var text, thoughts string
	for _, ev := range events {
		switch ev.name {
		case "response.output_text.delta":
			text += ev.data["delta"].(string)
		case "response.reasoning_summary_text.delta":
			thoughts += ev.data["delta"].(string)
		}
	}
	require.Equal(t, "firstsecond", thoughts)
	require.Equal(t, want, text)
	require.Equal(t, "response.completed", events[len(events)-1].name)
}

func TestGeminiConvertedOutputRejectsUnsupportedMedia(t *testing.T) {
	setMediaStreamTimeout(t)
	for name, part := range map[string]dto.GeminiPart{
		"audio":       {InlineData: &dto.GeminiInlineData{MimeType: "audio/wav", Data: "QUJD"}},
		"video":       {InlineData: &dto.GeminiInlineData{MimeType: "video/mp4", Data: "QUJD"}},
		"not-image":   {InlineData: &dto.GeminiInlineData{MimeType: "imagefoo", Data: "QUJD"}},
		"empty-image": {InlineData: &dto.GeminiInlineData{MimeType: "image/png"}},
		"file":        {FileData: &dto.GeminiFileData{MimeType: "image/png", FileUri: "gs://example/private"}},
	} {
		payload := dto.GeminiChatResponse{Candidates: textCandidate("STOP", part)}
		for _, format := range []string{"chat", "responses"} {
			t.Run(format+"/"+name, func(t *testing.T) {
				full, stream := GeminiChatHandler, GeminiChatStreamHandler
				if format == "responses" {
					full, stream = GeminiResponsesHandler, GeminiResponsesStreamHandler
				}
				c, _ := newResponsesTestContext()
				info := newResponsesTestInfo(nil)
				info.RelayFormat = types.RelayFormatOpenAI
				_, apiErr := full(c, info, geminiResponsesHTTPResponse(t, payload))
				require.NotNil(t, apiErr)
				require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
				require.False(t, c.Writer.Written())

				c, _ = newResponsesTestContext()
				info.IsStream = true
				_, apiErr = stream(c, info, geminiResponsesStreamHTTPResponse(t, payload))
				require.NotNil(t, apiErr)
				require.Equal(t, types.ErrorCodeBadResponseBody, apiErr.GetErrorCode())
				require.False(t, c.Writer.Written())

				c, rec := newResponsesTestContext()
				first := dto.GeminiChatResponse{Candidates: textCandidate("", dto.GeminiPart{Text: "partial"})}
				mixed := dto.GeminiChatResponse{Candidates: textCandidate("STOP", dto.GeminiPart{Text: "same chunk"}, part)}
				_, apiErr = stream(c, info, geminiResponsesStreamHTTPResponse(t, first, mixed, mixedGeminiOutput()))
				require.Nil(t, apiErr, "an SSE error must not trigger a second HTTP response")
				body := rec.Body.String()
				require.Contains(t, body, "partial")
				require.Contains(t, body, "unsupported Gemini")
				require.NotContains(t, body, "same chunk")
				require.NotContains(t, body, "QUJD")
				require.NotContains(t, body, "private")
				require.NotContains(t, body, "![image]")
				if format == "responses" {
					events := parseResponsesSSE(t, body)
					last := events[len(events)-1]
					require.Equal(t, "response.failed", last.name)
					failed := last.data["response"].(map[string]any)
					require.Equal(t, "failed", failed["status"])
					message := failed["output"].([]any)[0].(map[string]any)
					require.Equal(t, "incomplete", message["status"])
					require.Equal(t, "partial", messageText(message))
					require.NotContains(t, body, "response.completed")
				} else {
					require.Equal(t, 1, strings.Count(body, `"error":`))
					require.NotContains(t, body, `"finish_reason":"stop"`)
				}
			})
		}
	}
}

func TestGeminiNativeStreamPreservesMediaButOnlyCountsImages(t *testing.T) {
	setMediaStreamTimeout(t)
	c, rec := newResponsesTestContext()
	info := newResponsesTestInfo(nil)
	info.RelayFormat = types.RelayFormatGemini
	info.IsStream = true
	payload := dto.GeminiChatResponse{Candidates: textCandidate("STOP",
		dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "audio/wav", Data: "QUJD"}},
		dto.GeminiPart{FileData: &dto.GeminiFileData{FileUri: "gs://example/file"}},
		signedImage("SIGI"),
	)}
	usage, apiErr := GeminiTextGenerationStreamHandler(c, info, geminiResponsesStreamHTTPResponse(t, payload))
	require.Nil(t, apiErr)
	require.Equal(t, 1400, usage.CompletionTokens)
	expected, err := common.Marshal(payload)
	require.NoError(t, err)
	require.Equal(t, "data: "+string(expected), strings.TrimSpace(rec.Body.String()))
}
