package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func convertGeminiChatJSON(t *testing.T, raw string) (*dto.GeneralOpenAIRequest, error) {
	t.Helper()
	var request dto.GeminiChatRequest
	require.NoError(t, common.UnmarshalJsonStr(raw, &request))
	return GeminiToOpenAIRequest(&request, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "chat-target"},
		IsStream:    true,
	})
}

func TestGeminiToOpenAIRequestOrderedMedia(t *testing.T) {
	request, err := convertGeminiChatJSON(t, `{"contents":[{"role":"user","parts":[
		{"text":"before"},
		{"inlineData":{"mimeType":"image/png","data":"iVBORw=="}},
		{"inline_data":{"mime_type":"audio/wav","data":"UklGRg=="}},
		{"fileData":{"mimeType":"image/jpeg","fileUri":"https://cdn.example.test/photo?sig=abc&version=2"}},
		{"text":"between"},
		{"inline_data":{"mime_type":"application/pdf","display_name":"report.pdf","data":"JVBERi0="}},
		{"inlineData":{"mimeType":"audio/mpeg","data":"SUQz"}},
		{"inlineData":{"mimeType":"image/webp","data":"UklGRg=="}},
		{"inlineData":{"mimeType":"audio/mp3","data":"SUQz"}},
		{"inlineData":{"mimeType":"image/jpeg","data":"/9j/"}},
		{"file_data":{"mime_type":"image/webp","file_uri":"http://images.example.test/photo.webp"}},
		{"inlineData":{"mimeType":"application/pdf","data":"JVBERi0="}},
		{"text":"after"}
	]}]}`)
	require.NoError(t, err)
	messages, err := common.Marshal(request.Messages)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","content":[
		{"type":"text","text":"before"},
		{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw==","detail":"auto"}},
		{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}},
		{"type":"image_url","image_url":{"url":"https://cdn.example.test/photo?sig=abc&version=2","detail":"auto"}},
		{"type":"text","text":"between"},
		{"type":"file","file":{"filename":"report.pdf","file_data":"JVBERi0="}},
		{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}},
		{"type":"image_url","image_url":{"url":"data:image/webp;base64,UklGRg==","detail":"auto"}},
		{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}},
		{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,/9j/","detail":"auto"}},
		{"type":"image_url","image_url":{"url":"http://images.example.test/photo.webp","detail":"auto"}},
		{"type":"file","file":{"file_data":"JVBERi0="}},
		{"type":"text","text":"after"}
	]}]`, string(messages))
}

func TestGeminiToOpenAIRequestTextAndTools(t *testing.T) {
	request, err := convertGeminiChatJSON(t, `{
		"systemInstruction":{"parts":[{"text":"first"},{"text":"second"}]},
		"generationConfig":{"responseModalities":["TEXT"],"responseFormat":{"text":{}},"responseMimeType":"application/json","temperature":0,"speechConfig":null},
		"tools":[{"functionDeclarations":[{"name":"lookup"}]}],
		"contents":[
			{"parts":[{"text":"hello"}]},
			{"role":"model","parts":[{"text":"checking"},{"functionCall":{"name":"lookup","args":{"n":2}}}]},
			{"role":"function","parts":[{"functionResponse":{"name":"lookup","response":{"value":42},"parts":[]}}]},
			{"role":"model","parts":[{"text":"done"}]}
		]
	}`)
	require.NoError(t, err)
	require.Equal(t, "chat-target", request.Model)
	require.True(t, *request.Stream)
	require.Zero(t, *request.Temperature)
	require.Len(t, request.Tools, 1)
	require.Equal(t, "lookup", request.Tools[0].Function.Name)
	require.Len(t, request.Messages, 5)
	require.Equal(t, "system", request.Messages[0].Role)
	require.Equal(t, "first\nsecond", request.Messages[0].Content)
	require.Equal(t, "hello", request.Messages[1].Content)
	require.Equal(t, "assistant", request.Messages[2].Role)
	require.Equal(t, "checking", request.Messages[2].Content)
	calls := request.Messages[2].ParseToolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "lookup", calls[0].Function.Name)
	require.JSONEq(t, `{"n":2}`, calls[0].Function.Arguments)
	require.Equal(t, "tool", request.Messages[3].Role)
	require.JSONEq(t, `{"value":42}`, request.Messages[3].StringContent())
	require.Equal(t, "done", request.Messages[4].Content)
}

func TestGeminiToOpenAIRequestRejectsUnsupportedMedia(t *testing.T) {
	const image = `"inlineData":{"mimeType":"image/png","data":"SECRET=="}`
	for _, tc := range []struct{ name, role, part string }{
		{"model image", "model", image},
		{"function image", "function", image},
		{"unknown role", "SECRET", image},
		{"multiple sources", "user", image + `,"fileData":{"mimeType":"image/png","fileUri":"https://cdn.example.test/p.png"}`},
		{"text masking media", "user", `"text":"ok",` + image},
		{"video", "user", `"inlineData":{"mimeType":"video/mp4","data":"SECRET=="}`},
		{"unsupported image", "user", `"inlineData":{"mimeType":"image/heic","data":"SECRET=="}`},
		{"unsupported audio", "user", `"inlineData":{"mimeType":"audio/ogg","data":"SECRET=="}`},
		{"unsupported document", "user", `"inlineData":{"mimeType":"text/plain","data":"SECRET=="}`},
		{"no MIME", "user", `"inlineData":{"data":"SECRET=="}`},
		{"no data", "user", `"inlineData":{"mimeType":"image/png"}`},
		{"data URI", "user", `"inlineData":{"mimeType":"application/pdf","data":"data:application/pdf;base64,SECRET=="}`},
		{"audio URL", "user", `"fileData":{"mimeType":"audio/wav","fileUri":"https://cdn.example.test/SECRET"}`},
		{"PDF URL", "user", `"fileData":{"mimeType":"application/pdf","fileUri":"https://cdn.example.test/SECRET"}`},
		{"video URL", "user", `"fileData":{"mimeType":"video/mp4","fileUri":"https://cdn.example.test/SECRET"}`},
		{"display name", "user", `"inlineData":{"mimeType":"image/png","displayName":"SECRET","data":"iVBORw=="}`},
		{"file display name", "user", `"fileData":{"mimeType":"image/png","fileUri":"https://cdn.example.test/p.png","displayName":"SECRET"}`},
		{"media processing", "user", image + `,"media_processing":"SECRET"`},
		{"media resolution", "user", image + `,"mediaResolution":{"level":"SECRET"}`},
		{"image metadata", "user", image + `,"imageMetadata":{}`},
		{"video metadata", "user", image + `,"video_metadata":{}`},
		{"audio metadata", "user", `"inlineData":{"mimeType":"audio/wav","data":"UklGRg=="},"audio_metadata":{"startOffset":"SECRET"}`},
		{"audio transcription", "user", `"audioTranscription":{"text":"SECRET"}`},
		{"document metadata", "user", `"inlineData":{"mimeType":"application/pdf","data":"SECRET=="},"documentMetadata":{}`},
		{"part metadata", "user", image + `,"partMetadata":{"source":"SECRET"}`},
		{"tool image", "user", `"functionResponse":{"response":{},"parts":[{` + image + `}]}`},
		{"tool file", "function", `"function_response":{"response":{},"parts":[{"file_data":{"file_uri":"files/SECRET"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := convertGeminiChatJSON(t, `{"contents":[{"parts":[{"text":"before"}]},{"role":"`+tc.role+`","parts":[{"text":"prefix"},{`+tc.part+`}]}]}`)
			require.Nil(t, request)
			require.ErrorIs(t, err, types.ErrUnsupportedMedia)
			require.ErrorContains(t, err, "contents[1].parts[1]")
			require.NotContains(t, err.Error(), "SECRET")
		})
	}
}

func TestGeminiToOpenAIRequestRejectsNonPublicImageReferences(t *testing.T) {
	for _, source := range []string{
		"files/SECRET", "gs://bucket/SECRET", "https://generativelanguage.googleapis.com/v1beta/files/SECRET",
		"https://storage.googleapis.com/bucket/SECRET", "https://www.youtube.com/watch?v=SECRET", "https://youtu.be/SECRET",
		"ftp://example.test/SECRET", "https:///SECRET", "https://invalid:port/SECRET", "http://localhost/SECRET",
		"https://127.0.0.1/SECRET", "http://[::1]/SECRET", "https://10.0.0.1/SECRET", "https://user:SECRET@cdn.example.test/p.png",
	} {
		t.Run(source, func(t *testing.T) {
			request, err := convertGeminiChatJSON(t, `{"contents":[{"parts":[{"fileData":{"mimeType":"image/png","fileUri":"`+source+`"}}]}]}`)
			require.Nil(t, request)
			require.ErrorIs(t, err, types.ErrUnsupportedMedia)
			require.ErrorContains(t, err, "contents[0].parts[0]")
			require.NotContains(t, err.Error(), "SECRET")
		})
	}
}

func TestGeminiToOpenAIRequestRejectsMediaConfiguration(t *testing.T) {
	for _, tc := range []struct{ field, config string }{
		{"responseModalities[1]", `"responseModalities":["TEXT","IMAGE"]`},
		{"responseModalities[0]", `"response_modalities":["AUDIO"]`},
		{"imageConfig", `"imageConfig":{}`},
		{"speechConfig", `"speech_config":{"voiceConfig":"SECRET"}`},
		{"responseMimeType", `"responseMimeType":"image/png"`},
		{"responseFormat", `"response_format":{"image":{}}`},
		{"responseFormat", `"responseFormat":{"audio":{}}`},
		{"responseFormat", `"responseFormat":{"video":{}}`},
		{"mediaResolution", `"mediaResolution":"MEDIA_RESOLUTION_HIGH"`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			request, err := convertGeminiChatJSON(t, `{"generation_config":{`+tc.config+`},"contents":[{"parts":[{"text":"hello"}]}]}`)
			require.Nil(t, request)
			require.ErrorIs(t, err, types.ErrUnsupportedMedia)
			require.ErrorContains(t, err, "generationConfig."+tc.field)
			require.NotContains(t, err.Error(), "SECRET")
		})
	}

	request, err := convertGeminiChatJSON(t, `{"system_instruction":{"parts":[{"text":"first"},{"inlineData":{"mimeType":"image/png","data":"SECRET=="}}]}}`)
	require.Nil(t, request)
	require.ErrorIs(t, err, types.ErrUnsupportedMedia)
	require.ErrorContains(t, err, "systemInstruction.parts[1]")
	require.NotContains(t, err.Error(), "SECRET")
}
