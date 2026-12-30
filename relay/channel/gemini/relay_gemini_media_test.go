package gemini

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatToGeminiMixedMediaAndExplicitTextOnly(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{
		"model":"gemini-2.5-flash-image", "modalities":["text"], "messages":[{"role":"user","content":[
			{"type":"text","text":"first"},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}},
			{"type":"input_audio","input_audio":{"data":"AAAB","format":"mp3"}},
			{"type":"file","file":{"file_data":"JVBERi0x","filename":"report.pdf"}},
			{"type":"video_url","video_url":{"url":"data:video/webm;base64,AAAC"}},
			{"type":"text","text":"last"}
		]}]}`, &req))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, UpstreamModelName: req.Model}}
	converted, err := CovertOpenAI2Gemini(c, req, info)
	require.NoError(t, err)
	require.Equal(t, []string{"TEXT"}, converted.GenerationConfig.ResponseModalities)
	got, err := common.Marshal(converted.Contents)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","parts":[
		{"text":"first"},
		{"inlineData":{"mimeType":"image/png","data":"AAAA"}},
		{"inlineData":{"mimeType":"audio/mpeg","data":"AAAB"}},
		{"inlineData":{"mimeType":"application/pdf","data":"JVBERi0x","displayName":"report.pdf"}},
		{"inlineData":{"mimeType":"video/webm","data":"AAAC"}},
		{"text":"last"}
	]}]`, string(got))
}

func TestResponsesToGeminiUsesGenerationMediaTypes(t *testing.T) {
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-2.5-flash", "input":[{"role":"user","content":[
		{"type":"input_audio","audio_url":"data:audio/ogg;base64,AAAA"},
		{"type":"input_text","text":"quote both"},
		{"type":"input_file","file_data":"AAAA","filename":"report.docx"}
	]}]}`, &req))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, UpstreamModelName: req.Model}}
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, req)
	require.NoError(t, err)
	got, err := common.Marshal(converted.(*dto.GeminiChatRequest).Contents)
	require.NoError(t, err)
	require.JSONEq(t, `[{"role":"user","parts":[
		{"inlineData":{"mimeType":"audio/ogg","data":"AAAA"}},
		{"text":"quote both"},
		{"inlineData":{"mimeType":"application/vnd.openxmlformats-officedocument.wordprocessingml.document","data":"AAAA","displayName":"report.docx"}}
	]}]`, string(got))
}

func TestResponsesToGeminiDownloadsFileURLOnce(t *testing.T) {
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1"))
	}))
	t.Cleanup(server.Close)
	downloadLimit := constant.MaxFileDownloadMB
	t.Cleanup(func() { constant.MaxFileDownloadMB = downloadLimit })
	constant.MaxFileDownloadMB = 1
	fetchSettings := system_setting.GetFetchSetting()
	previous := *fetchSettings
	t.Cleanup(func() { *fetchSettings = previous })
	fetchSettings.AllowPrivateIp = true
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	fetchSettings.AllowedPorts = []string{serverURL.Port()}
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	fileURL := strconv.Quote(server.URL + "/report.pdf")
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-2.5-flash", "input":[{"role":"user","content":[
		{"type":"input_file","file_url":`+fileURL+`},
		{"type":"input_file","file_url":`+fileURL+`}
	]}]}`, &req))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() { service.CleanupFileSources(c) })
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, UpstreamModelName: req.Model}}
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, req)
	require.NoError(t, err)
	parts := converted.(*dto.GeminiChatRequest).Contents[0].Parts
	require.Len(t, parts, 2)
	for _, part := range parts {
		require.Equal(t, "application/pdf", part.InlineData.MimeType)
		require.Equal(t, "JVBERi0x", part.InlineData.Data)
	}
	require.EqualValues(t, 1, downloads.Load())
}

func TestResponsesToGeminiRejectsUnportableMedia(t *testing.T) {
	for _, rejected := range []string{
		`{"type":"input_file","file_id":"opaque-file"}`,
		`{"type":"input_video_reference","video_id":"opaque-file"}`,
		`{"type":"input_image","image_url":"data:image/png;base64,AAAA","detail":"high"}`,
		`{"type":"input_audio","audio_url":"data:audio/pcm;base64,AAAA","format":{"type":"audio/pcm","sample_rate":16000}}`,
	} {
		var req dto.OpenAIResponsesRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-2.5-flash", "input":[{"role":"user","content":[{"type":"input_text","text":"first"},`+rejected+`]}]}`, &req))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, UpstreamModelName: req.Model}}
		_, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, req)
		require.ErrorIs(t, err, types.ErrUnsupportedMedia)
		require.ErrorContains(t, err, "content[1]")
		require.NotContains(t, err.Error(), "opaque-file")
	}
}

func TestChatToGeminiReplaysMarkdownImageWithoutLosingText(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeGemini, UpstreamModelName: "gemini-2.5-flash-image"}}
	converted, err := CovertOpenAI2Gemini(c, dto.GeneralOpenAIRequest{Messages: []dto.Message{{
		Role: "assistant", Content: "before ![external](https://example.com/one.png) ![image](data:image/png;base64,AAAA) after",
	}}}, info)
	require.NoError(t, err)
	parts := converted.Contents[0].Parts
	require.Len(t, parts, 3)
	require.Equal(t, "before ![external](https://example.com/one.png) ", parts[0].Text)
	require.Equal(t, "AAAA", parts[1].InlineData.Data)
	require.Equal(t, " after", parts[2].Text)
}
