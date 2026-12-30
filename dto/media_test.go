package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestChatAudioWireMetadata(t *testing.T) {
	const audio = `{"id":"audio-1","data":"AAAA","transcript":"hello","expires_at":0,"extra":false}`
	for _, target := range []any{&Message{}, &ChatCompletionsStreamResponseChoiceDelta{}} {
		body := `{"role":"assistant","content":"hello","audio":` + audio + `}`
		require.NoError(t, common.UnmarshalJsonStr(body, target))
		encoded, err := common.Marshal(target)
		require.NoError(t, err)
		require.JSONEq(t, body, string(encoded))
	}
}

func TestChatMediaContentWireAndSources(t *testing.T) {
	const body = `{"role":"user","content":[
		{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA","mime_type":"image/png"}},
		{"type":"image_url","image_url":{"url":"https://example.com/image","detail":"low"}},
		{"type":"file","file":{"file_name":"legacy.pdf","file_data":"JVBERi0x"},"cache_control":{"type":"ephemeral"}},
		{"type":"file","file":{"filename":"new.pdf","file_name":"old.pdf","file_id":"file-1"}},
		{"type":"video_url","video_url":"https://example.com/a.mp4"},
		{"type":"video_url","video_url":{"url":"data:video/webm;base64,AAAA"}}
	]}`
	var msg Message
	require.NoError(t, common.UnmarshalJsonStr(body, &msg))
	parts, err := msg.ParseContentForConversion()
	require.NoError(t, err)
	require.Len(t, parts, 6)
	require.Equal(t, parts, msg.ParseContent())
	require.Empty(t, parts[0].GetImageMedia().Detail)
	require.Equal(t, "image/png", parts[0].GetImageMedia().MimeType)
	require.Equal(t, "low", parts[1].ToFileMeta().Detail)
	require.Equal(t, "legacy.pdf", parts[2].GetFile().FileName)
	require.JSONEq(t, `{"type":"ephemeral"}`, string(parts[2].CacheControl))
	require.Equal(t, &MessageFile{FileName: "new.pdf", FileId: "file-1"}, parts[3].GetFile())
	require.Nil(t, parts[3].ToFileSource())
	require.True(t, parts[4].ToFileSource().IsURL())
	require.Equal(t, "data:video/webm;base64,AAAA", parts[5].GetVideoUrl().Url)

	source := types.NewBase64FileSource("not-on-wire", "image/png")
	parts[0].FileSource = source
	require.Same(t, source, parts[0].ToFileSource())
	encoded, err := common.Marshal(parts[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}`, string(encoded))
	encoded, err = common.Marshal(msg)
	require.NoError(t, err)
	require.JSONEq(t, body, string(encoded))
}

func TestChatMediaConversionValidatesOriginalParts(t *testing.T) {
	for _, bad := range []string{
		`{"type":"file","file":{"filename":"private"}}`,
		`{"type":"file","file":{"file_id":"private","file_data":"AAAA"}}`,
		`{"type":"image_url","image_url":{"url":42}}`,
		`{"type":"video_url","video_url":{}}`,
		`{"type":"input_audio","input_audio":{"data":"private"}}`,
		`{"type":"input_audio","input_audio":{"data":"https://example.com/private","format":"wav"}}`,
	} {
		var msg Message
		require.NoError(t, common.UnmarshalJsonStr(`{"role":"user","content":[{"type":"text","text":"first"},{"type":"unrelated"},`+bad+`]}`, &msg))
		require.Equal(t, "first", msg.ParseContent()[0].Text)
		parts, err := msg.ParseContentForConversion()
		require.Nil(t, parts)
		require.ErrorIs(t, err, types.ErrUnsupportedMedia)
		require.ErrorContains(t, err, "content[2]")
		require.NotContains(t, err.Error(), "private")
	}
	var typed Message
	typed.SetMediaContent([]MediaContent{{Type: ContentTypeFile}})
	_, err := typed.ParseContentForConversion()
	require.ErrorIs(t, err, types.ErrUnsupportedMedia)
	require.ErrorContains(t, err, "content[0]")
	typed.SetMediaContent([]MediaContent{{Type: ContentTypeFile, FileSource: types.NewBase64FileSource("AAAA", "application/pdf")}})
	_, err = typed.ParseContentForConversion()
	require.NoError(t, err)
}

func TestResponsesMediaSourcesAndEstimation(t *testing.T) {
	const body = `{"model":"m","input":[
		{"type":"input_image","image_url":{"url":"https://example.com/img","detail":"low"}},
		{"role":"user","content":[
			{"type":"input_text","text":"first"},
			{"type":"input_file","file_url":{"url":"https://example.com/file"},"filename":"doc.pdf","detail":"high"},
			{"type":"input_file","file_data":"JVBERi0x","file_name":"legacy.pdf"},
			{"type":"input_audio","audio_url":"data:audio/pcm;base64,AAAA","format":{"type":"audio/pcm","sample_rate":16000,"channels":1}},
			{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}},
			{"type":"input_image","file_id":"file-img"},
			{"type":"input_file","file_id":"file-doc"},
			{"type":"input_audio","file_id":"file-audio"},
			{"type":"input_audio","audio_url":"https://example.com/sound"},
			{"type":"input_video_reference","video_id":"vid-1"},
			{"type":"input_file","file_data":42}
		]},
		{"role":"user","content":"last"}
	]}`
	var req OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(body, &req))
	inputs := req.ParseInput()
	require.Len(t, inputs, 12)
	require.Equal(t, "doc.pdf", inputs[2].FileName)
	require.Equal(t, "legacy.pdf", inputs[3].FileName)
	require.JSONEq(t, `{"type":"audio/pcm","sample_rate":16000,"channels":1}`, string(inputs[4].AudioFormat))
	require.Equal(t, "file-img", inputs[6].FileId)
	require.Equal(t, "file-doc", inputs[7].FileId)
	require.Equal(t, "file-audio", inputs[8].FileId)
	require.Equal(t, "https://example.com/sound", inputs[9].AudioUrl)
	require.Equal(t, "vid-1", inputs[10].VideoId)
	for _, input := range inputs[6:11] {
		require.Nil(t, input.ToFileMeta())
	}
	meta := req.GetTokenCountMeta()
	require.Equal(t, "first\nlast", meta.CombineText)
	require.Len(t, meta.Files, 5)
	require.Equal(t, types.FileTypeImage, meta.Files[0].FileType)
	require.Equal(t, "low", meta.Files[0].Detail)
	require.Equal(t, "high", meta.Files[1].Detail)
	require.True(t, meta.Files[1].Source.IsURL())
	require.Equal(t, "JVBERi0x", meta.Files[2].Source.GetRawData())
	require.Equal(t, types.FileTypeAudio, meta.Files[3].FileType)
	require.Equal(t, "data:audio/pcm;base64,AAAA", meta.Files[3].Source.GetRawData())
	require.Equal(t, "audio/wav", meta.Files[4].Source.(*types.Base64Source).MimeType)
	encoded, err := common.Marshal(req)
	require.NoError(t, err)
	require.JSONEq(t, body, string(encoded))
}

func TestMediaRejectsMissingAndAmbiguousSources(t *testing.T) {
	for _, raw := range []string{
		`{"type":"input_image","image_url":{"url":false}}`,
		`{"type":"input_file","file_id":"private","file_data":"AAAA"}`,
		`{"type":"input_image","image_url":"private","file_id":"private"}`,
		`{"type":"input_audio","audio_url":"private","input_audio":{"data":"AAAA","format":"wav"}}`,
		`{"type":"input_video_reference"}`,
	} {
		var part map[string]any
		require.NoError(t, common.UnmarshalJsonStr(raw, &part))
		_, err := ParseMediaInput(part)
		require.ErrorIs(t, err, types.ErrUnsupportedMedia)
		require.NotContains(t, err.Error(), "private")
	}
	const remote = "https://example.com/audio.wav"
	chat := MediaContent{Type: ContentTypeInputAudio, InputAudio: &MessageInputAudio{Data: remote, Format: "wav"}}
	require.Nil(t, chat.ToFileSource())
	gemini := GeminiInlineData{MimeType: "audio/wav", Data: remote}
	require.Nil(t, gemini.ToFileSource())
}

func TestGeminiMediaMetadataRoundTrip(t *testing.T) {
	const snake = `{"contents":[{"parts":[
		{"inline_data":{"mime_type":"audio/wav","data":"AAAA","display_name":"sound"},
		 "media_processing":{"enabled":false},"media_resolution":{"level":"LOW"},
		 "video_metadata":{"fps":0},"audio_metadata":{"rate":16000},"image_metadata":{},
		 "document_metadata":[1],"spreadsheet_metadata":false,"audio_transcription":"hi","part_metadata":null},
		{"file_data":{"mime_type":"application/pdf","file_uri":"gs://bucket/doc","display_name":"doc"}},
		{"function_response":{"name":"f","response":{},"parts":[{"inline_data":{"extra":0}}]}}
	]}],"generation_config":{"media_resolution":"HIGH","response_format":{"text":{"strict":false}},"top_k":0}}`
	const camel = `{"contents":[{"parts":[
		{"inlineData":{"mimeType":"audio/wav","data":"AAAA","displayName":"sound"},
		 "mediaProcessing":{"enabled":false},"mediaResolution":{"level":"LOW"},
		 "videoMetadata":{"fps":0},"audioMetadata":{"rate":16000},"imageMetadata":{},
		 "documentMetadata":[1],"spreadsheetMetadata":false,"audioTranscription":"hi","partMetadata":null},
		{"fileData":{"mimeType":"application/pdf","fileUri":"gs://bucket/doc","displayName":"doc"}},
		{"functionResponse":{"name":"f","response":{},"parts":[{"inline_data":{"extra":0}}]}}
	]}],"generationConfig":{"mediaResolution":"HIGH","responseFormat":{"text":{"strict":false}},"topK":0}}`
	for _, body := range []string{snake, camel} {
		var req GeminiChatRequest
		require.NoError(t, common.UnmarshalJsonStr(body, &req))
		encoded, err := common.Marshal(req)
		require.NoError(t, err)
		require.JSONEq(t, camel, string(encoded))
	}
}
