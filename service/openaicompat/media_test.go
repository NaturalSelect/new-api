package openaicompat

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaBridgeWireShapes(t *testing.T) {
	var chat dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{
		"model":"test-model", "messages":[{"role":"user","content":[
			{"type":"text","text":"first"},
			{"type":"image_url","image_url":{"url":"https://example.com/photo.jpg","detail":"low"}},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}},
			{"type":"input_audio","input_audio":{"data":"AAAA","format":"mp3"}},
			{"type":"file","file":{"filename":"a.pdf","file_data":"JVBERi0x"}},
			{"type":"text","text":"last"}
		]}]}`, &chat))
	responses, err := ChatCompletionsRequestToResponsesRequest(&chat)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","content":[
		{"type":"input_text","text":"first"},
		{"type":"input_image","image_url":"https://example.com/photo.jpg","detail":"low"},
		{"type":"input_image","image_url":"data:image/png;base64,AAAA"},
		{"type":"input_audio","audio_url":"data:audio/mpeg;base64,AAAA"},
		{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,JVBERi0x"},
		{"type":"input_text","text":"last"}
	]}]`, string(responses.Input))

	replayed, err := ResponsesRequestToChatCompletionsRequest(responses)
	require.NoError(t, err)
	originalJSON, err := common.Marshal(chat.Messages)
	require.NoError(t, err)
	replayedJSON, err := common.Marshal(replayed.Messages)
	require.NoError(t, err)
	require.JSONEq(t, string(originalJSON), string(replayedJSON))
}

func TestOpenAIChatFileIDRequiresCompatibleStore(t *testing.T) {
	var chat dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"test-model","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file-test"}}]}]}`, &chat))
	responses, err := ChatCompletionsRequestToResponsesRequestWithFileStore(&chat, true)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","content":[{"type":"input_file","file_id":"file-test"}]}]`, string(responses.Input))
	_, err = ChatCompletionsRequestToResponsesRequestWithFileStore(&chat, false)
	require.ErrorIs(t, err, types.ErrUnsupportedMedia)
	require.NotContains(t, err.Error(), "file-test")
}

func TestOpenAIResponsesMediaBridgeRejectsLoss(t *testing.T) {
	for name, part := range map[string]string{
		"unknown image ID": `{"type":"input_image","file_id":"opaque-source"}`,
		"ambiguous image":  `{"type":"input_image","file_id":"opaque-source","image_url":"https://example.com/opaque-source"}`,
		"file URL":         `{"type":"input_file","file_url":"https://example.com/opaque-source"}`,
		"document MIME":    `{"type":"input_file","file_data":"data:text/plain;base64,AAAA"}`,
		"file detail":      `{"type":"input_file","file_data":"data:application/pdf;base64,JVBERi0x","detail":"high"}`,
		"remote audio":     `{"type":"input_audio","audio_url":"https://example.com/opaque-source"}`,
		"PCM":              `{"type":"input_audio","audio_url":"data:audio/pcm;base64,AAAA","format":{"type":"audio/pcm","sample_rate":16000}}`,
		"video storage":    `{"type":"input_video_reference","file_id":"opaque-source"}`,
	} {
		t.Run(name, func(t *testing.T) {
			request := parseResponsesRequest(t, `{"model":"test-model","input":[{"role":"user","content":[{"type":"input_text","text":"keep me"},`+part+`]}]}`)
			_, err := ResponsesRequestToChatCompletionsRequest(request)
			require.ErrorIs(t, err, types.ErrUnsupportedMedia)
			require.ErrorContains(t, err, "content[1]")
			require.NotContains(t, err.Error(), "opaque-source")
		})
	}
}

func TestOpenAIResponsesMediaBridgeRejectsHostedMedia(t *testing.T) {
	for _, tool := range []string{"image_generation", "video_read"} {
		req := parseResponsesRequest(t, `{"model":"test-model","input":"hi","tools":[{"type":"`+tool+`"}]}`)
		_, err := ResponsesRequestToChatCompletionsRequest(req)
		require.ErrorIs(t, err, types.ErrUnsupportedMedia)
		require.ErrorContains(t, err, "tools[0]")
	}
}

func TestOpenAIChatMediaBridgeRejectsUnsupportedOutputAndVideo(t *testing.T) {
	for _, fields := range []string{
		`"modalities":["text","audio"], "messages":[{"role":"user","content":"hi"}]`,
		`"audio":{"voice":"alloy","format":"wav"}, "messages":[{"role":"user","content":"hi"}]`,
		`"messages":[{"role":"assistant","audio":{"id":"audio-test"}},{"role":"user","content":"hi"}]`,
		`"messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"https://example.com/video.mp4"}}]}]`,
	} {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"model":"test-model",`+fields+`}`, &req))
		_, err := ChatCompletionsRequestToResponsesRequest(&req)
		require.ErrorIs(t, err, types.ErrUnsupportedMedia)
	}
}
