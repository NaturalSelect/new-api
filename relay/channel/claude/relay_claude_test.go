package claude

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFormatClaudeResponseInfo_MessageStart(t *testing.T) {
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_start",
		Message: &dto.ClaudeMediaMessage{
			Id:    "msg_123",
			Model: "claude-3-5-sonnet",
			Usage: &dto.ClaudeUsage{
				InputTokens:              100,
				OutputTokens:             1,
				CacheCreationInputTokens: 50,
				CacheReadInputTokens:     30,
			},
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.ResponseId != "msg_123" {
		t.Errorf("ResponseId = %s, want msg_123", claudeInfo.ResponseId)
	}
	if claudeInfo.Model != "claude-3-5-sonnet" {
		t.Errorf("Model = %s, want claude-3-5-sonnet", claudeInfo.Model)
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_FullUsage(t *testing.T) {
	// message_start 先积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens: 1,
		},
	}

	// message_delta 带完整 usage（原生 Anthropic 场景）
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			InputTokens:              100,
			OutputTokens:             200,
			CacheCreationInputTokens: 50,
			CacheReadInputTokens:     30,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_OnlyOutputTokens(t *testing.T) {
	// 模拟 Bedrock: message_start 已积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens:            1,
			ClaudeCacheCreation5mTokens: 10,
			ClaudeCacheCreation1hTokens: 20,
		},
	}

	// Bedrock 的 message_delta 只有 output_tokens，缺少 input_tokens 和 cache 字段
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			OutputTokens: 200,
			// InputTokens, CacheCreationInputTokens, CacheReadInputTokens 都是 0
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	// PromptTokens 应保持 message_start 的值（因为 message_delta 的 InputTokens=0，不更新）
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	// cache 字段应保持 message_start 的值
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation5mTokens != 10 {
		t.Errorf("ClaudeCacheCreation5mTokens = %d, want 10", claudeInfo.Usage.ClaudeCacheCreation5mTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation1hTokens != 20 {
		t.Errorf("ClaudeCacheCreation1hTokens = %d, want 20", claudeInfo.Usage.ClaudeCacheCreation1hTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_NilClaudeInfo(t *testing.T) {
	claudeResponse := &dto.ClaudeResponse{Type: "message_start"}
	ok := FormatClaudeResponseInfo(claudeResponse, nil, nil)
	if ok {
		t.Error("expected false for nil claudeInfo")
	}
}

func TestFormatClaudeResponseInfo_ContentBlockDelta(t *testing.T) {
	text := "hello"
	claudeInfo := &ClaudeResponseInfo{
		Usage:        &dto.Usage{},
		ResponseText: strings.Builder{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{
			Text: &text,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.ResponseText.String() != "hello" {
		t.Errorf("ResponseText = %q, want %q", claudeInfo.ResponseText.String(), "hello")
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsage(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
		UsageSemantic:               "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	if openAIUsage.PromptTokens != 180 {
		t.Fatalf("PromptTokens = %d, want 180", openAIUsage.PromptTokens)
	}
	if openAIUsage.InputTokens != 180 {
		t.Fatalf("InputTokens = %d, want 180", openAIUsage.InputTokens)
	}
	if openAIUsage.TotalTokens != 200 {
		t.Fatalf("TotalTokens = %d, want 200", openAIUsage.TotalTokens)
	}
	if openAIUsage.UsageSemantic != "openai" {
		t.Fatalf("UsageSemantic = %s, want openai", openAIUsage.UsageSemantic)
	}
	if openAIUsage.UsageSource != "anthropic" {
		t.Fatalf("UsageSource = %s, want anthropic", openAIUsage.UsageSource)
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsagePreservesCacheCreationRemainder(t *testing.T) {
	tests := []struct {
		name                    string
		cachedCreationTokens    int
		cacheCreationTokens5m   int
		cacheCreationTokens1h   int
		expectedTotalInputToken int
	}{
		{
			name:                    "prefers aggregate when it includes remainder",
			cachedCreationTokens:    50,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 180,
		},
		{
			name:                    "falls back to split tokens when aggregate missing",
			cachedCreationTokens:    0,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 160,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := &dto.Usage{
				PromptTokens:     100,
				CompletionTokens: 20,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:         30,
					CachedCreationTokens: tt.cachedCreationTokens,
				},
				ClaudeCacheCreation5mTokens: tt.cacheCreationTokens5m,
				ClaudeCacheCreation1hTokens: tt.cacheCreationTokens1h,
				UsageSemantic:               "anthropic",
			}

			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

			if openAIUsage.PromptTokens != tt.expectedTotalInputToken {
				t.Fatalf("PromptTokens = %d, want %d", openAIUsage.PromptTokens, tt.expectedTotalInputToken)
			}
			if openAIUsage.InputTokens != tt.expectedTotalInputToken {
				t.Fatalf("InputTokens = %d, want %d", openAIUsage.InputTokens, tt.expectedTotalInputToken)
			}
		})
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsageDefaultsAggregateCacheCreationTo5m(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		UsageSemantic: "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	require.Equal(t, 50, openAIUsage.ClaudeCacheCreation5mTokens)
	require.Equal(t, 0, openAIUsage.ClaudeCacheCreation1hTokens)
}

func TestRequestOpenAI2ClaudeMessage_IgnoresUnsupportedFileContent(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeText,
						Text: "see attachment",
					},
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "blob.bin",
							FileData: "JVBERi0xLjQK",
						},
					},
				},
			},
		},
	}

	claudeRequest, err := RequestOpenAI2ClaudeMessage(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)

	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 1)
	require.Equal(t, "text", content[0].Type)
	require.NotNil(t, content[0].Text)
	require.Equal(t, "see attachment", *content[0].Text)
}

func TestRequestOpenAI2ClaudeMessage_SupportsPDFFileContent(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "spec.pdf",
							FileData: "JVBERi0xLjQK",
						},
					},
					dto.MediaContent{
						Type: dto.ContentTypeText,
						Text: "summarize it",
					},
				},
			},
		},
	}

	claudeRequest, err := RequestOpenAI2ClaudeMessage(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)

	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 2)
	require.Equal(t, "document", content[0].Type)
	require.NotNil(t, content[0].Source)
	require.Equal(t, "base64", content[0].Source.Type)
	require.Equal(t, "application/pdf", content[0].Source.MediaType)
	require.Equal(t, "JVBERi0xLjQK", content[0].Source.Data)
	require.Equal(t, "text", content[1].Type)
	require.NotNil(t, content[1].Text)
	require.Equal(t, "summarize it", *content[1].Text)
}

func TestRequestOpenAI2ClaudeMessage_ConvertsTextFileContentToText(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "notes.txt",
							FileData: base64.StdEncoding.EncodeToString([]byte("alpha\nbeta")),
						},
					},
				},
			},
		},
	}

	claudeRequest, err := RequestOpenAI2ClaudeMessage(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)

	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 1)
	require.Equal(t, "text", content[0].Type)
	require.NotNil(t, content[0].Text)
	require.Equal(t, "alpha\nbeta", *content[0].Text)
}

func TestChatClaudeContentAndStop(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"stop":["end",null,42,"","\n"],"messages":[{"role":"user","content":[
		{"type":"file","file":{"filename":"brief.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQK"}},
		{"type":"file","file":{"file_data":"data:application/pdf;base64,JVBERi0xLjQK"}},
		{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}},
		{"type":"text","text":"summarize"}]}]}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.Equal(t, []string{"end", "\n"}, out.StopSequences)
	blocks := out.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.Len(t, blocks, 3)
	for _, block := range blocks[:2] {
		require.Equal(t, "document", block.Type)
		require.Equal(t, "JVBERi0xLjQK", block.Source.Data)
	}
	require.Equal(t, "summarize", blocks[2].GetText())
}

func TestChatClaudeRejectsUnsupportedOnlyTurn(t *testing.T) {
	for _, part := range []string{
		`{"type":"file","file":{"file_id":"f1"}}`,
		`{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}`,
	} {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(`{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"what?"},{"role":"user","content":[`+part+`]}]}`, &req))
		_, err := RequestOpenAI2ClaudeMessage(nil, req)
		require.ErrorContains(t, err, "unsupported content part")
	}
}

func TestChatClaudeCacheControlAndToolMedia(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{
		"tools":[{"type":"function","function":{"name":"show","cache_control":{"type":"ephemeral"}}}],
		"messages":[
		{"role":"system","content":[{"type":"text","text":"prefix","cache_control":{"type":"ephemeral","ttl":"1h"}}],"cache_control":{"type":"ephemeral"}},
		{"role":"user","content":"hi","cache_control":{"type":"ephemeral"}},
		{"role":"assistant","tool_calls":[{"type":"function","id":"a","function":{"name":"show","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"a","content":[{"type":"text","text":"ok","cache_control":{"type":"ephemeral"}},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGk="}}]}]}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(out.ParseSystem()[0].CacheControl))
	require.JSONEq(t, `{"type":"ephemeral"}`, string(out.Tools.([]any)[0].(*dto.Tool).CacheControl))
	require.JSONEq(t, `{"type":"ephemeral"}`, string(out.Messages[0].Content.([]dto.ClaudeMediaMessage)[0].CacheControl))
	body, err := common.Marshal(out.Messages[2].Content)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"tool_result","tool_use_id":"a","cache_control":{"type":"ephemeral"},"content":[{"type":"text","text":"ok"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGk="}}]}]`, string(body))
}

func TestChatClaudeMessages(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"messages":[
		{"role":"system","content":"S"},
		{"role":"developer","content":[{"type":"text","text":"D1"},{"type":"text","text":"D2"}]},
		{"role":"user","content":"\"first\""},
		{"role":"user","content":"\"second\""},
		{"role":"user","content":[{"type":"text","text":"third"}]}
	]}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	system := out.ParseSystem()
	require.Len(t, system, 3)
	require.Equal(t, "S", system[0].GetText())
	require.Equal(t, "D1", system[1].GetText())
	require.Equal(t, "D2", system[2].GetText())
	require.Len(t, out.Messages, 1)
	require.Equal(t, "user", out.Messages[0].Role)
	blocks, err := out.Messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, blocks, 3)
	require.Equal(t, `"first"`, blocks[0].GetText())
	require.Equal(t, `"second"`, blocks[1].GetText())
	require.Equal(t, "third", blocks[2].GetText())

	req.Messages = req.Messages[:1]
	out, err = RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.Len(t, out.Messages, 1)
	require.Equal(t, "user", out.Messages[0].Role)
	require.NotEmpty(t, out.Messages[0].Content)
}

func TestChatClaudeToolSchema(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{
		"messages":[{"role":"user","content":"time?"}],
		"tools":[
			{"type":"function","function":{"name":"time"}},
			{"type":"function","function":{"name":"weather","parameters":{"properties":{"city":{"type":"string"}},"additionalProperties":false}}},
			{"type":"function","function":{"name":"echo","parameters":{"type":"object","properties":{"s":{"type":"string"}},"required":["s"]}}}
		],"tool_choice":{"type":"function","function":{"name":"time"}}
	}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	tools, err := common.Marshal(out.Tools)
	require.NoError(t, err)
	require.JSONEq(t, `[
		{"name":"time","input_schema":{"type":"object","properties":{}}},
		{"name":"weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"additionalProperties":false}},
		{"name":"echo","input_schema":{"type":"object","properties":{"s":{"type":"string"}},"required":["s"]}}
	]`, string(tools))
	require.Equal(t, &dto.ClaudeToolChoice{Type: "tool", Name: "time"}, out.ToolChoice)
}

func TestChatClaudeToolHistory(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"messages":[
		{"role":"user","content":"check"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"A","type":"function","function":{"name":"time","arguments":"{}"}}]},
		{"role":"assistant","content":"","tool_calls":[{"id":"B","type":"function","function":{"name":"echo","arguments":"{\"s\":\"ok\"}"}}]},
		{"role":"tool","tool_call_id":"A","content":""},
		{"role":"tool","tool_call_id":"B","content":"ok"},
		{"role":"user","content":"continue"}
	]}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.Len(t, out.Messages, 3)
	history, err := common.Marshal(out.Messages[1:])
	require.NoError(t, err)
	require.JSONEq(t, `[
		{"role":"assistant","content":[{"type":"tool_use","id":"A","name":"time","input":{}},{"type":"tool_use","id":"B","name":"echo","input":{"s":"ok"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"A","content":""},{"type":"tool_result","tool_use_id":"B","content":"ok"},{"type":"text","text":"continue"}]}
	]`, string(history))
}

func TestChatClaudeResponseFormat(t *testing.T) {
	const schema = `{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"string"}},"required":["z","a"],"additionalProperties":false}`
	req := dto.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-6", ReasoningEffort: "high",
		Messages:       []dto.Message{{Role: "system", Content: "Keep it short."}, {Role: "user", Content: "answer"}},
		ResponseFormat: &dto.ResponseFormat{Type: "json_schema", JsonSchema: []byte(`{"name":"result","description":"Use metric units","strict":true,"schema":` + schema + `}`)},
	}
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.JSONEq(t, `{"effort":"high","format":{"type":"json_schema","schema":`+schema+`}}`, string(out.OutputConfig))
	require.Contains(t, string(out.OutputConfig), schema)
	system := out.ParseSystem()
	require.Len(t, system, 2)
	require.Equal(t, "Keep it short.", system[0].GetText())
	require.Contains(t, system[1].GetText(), "Use metric units")
	require.NotContains(t, system[1].GetText(), schema)

	req.Model, req.ReasoningEffort = "anthropic/claude-opus-4-1-20250805", ""
	out, err = RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.Empty(t, out.OutputConfig)
	system = out.ParseSystem()
	require.Len(t, system, 2)
	require.Contains(t, system[1].GetText(), schema)

	req.ResponseFormat = &dto.ResponseFormat{Type: "json_object"}
	out, err = RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	system = out.ParseSystem()
	require.Len(t, system, 2)
	require.Contains(t, system[1].GetText(), "JSON object")
}

func TestChatClaudeChannelSystemPrompt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		role     string
		override bool
		want     []string
	}{
		{"default", "", false, []string{"channel"}},
		{"client", "system", false, []string{"client"}},
		{"developer", "developer", false, []string{"client"}},
		{"override", "developer", true, []string{"channel", "client"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(nil)
			info := makeRelayInfo(false)
			info.ChannelSetting = dto.ChannelSettings{SystemPrompt: "channel", SystemPromptOverride: tc.override}
			req := &dto.GeneralOpenAIRequest{Model: "claude-sonnet-4-6", ResponseFormat: &dto.ResponseFormat{Type: "json_object"}}
			if tc.role != "" {
				req.Messages = append(req.Messages, dto.Message{Role: tc.role, Content: "client"})
			}
			req.Messages = append(req.Messages, dto.Message{Role: "user", Content: "hi"})
			converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, req)
			require.NoError(t, err)
			system := converted.(*dto.ClaudeRequest).ParseSystem()
			require.Len(t, system, len(tc.want)+1)
			for i, text := range tc.want {
				require.Equal(t, text, system[i].GetText())
			}
			require.Contains(t, system[len(tc.want)].GetText(), "JSON object")
			require.Equal(t, tc.override, common.GetContextKeyBool(c, constant.ContextKeySystemPromptOverride))
		})
	}
}

func TestRequestOpenAI2ClaudeMessageServiceTier(t *testing.T) {
	req := dto.GeneralOpenAIRequest{Model: "claude-sonnet-4-5", Messages: []dto.Message{{Role: "user", Content: "hello"}}}
	req.SetServiceTier("standard_only")
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	require.Equal(t, "standard_only", out.ServiceTier)
}

func TestChatClaudeThinkingConstraints(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		wantMax      uint
		wantThinking *dto.Thinking
		wantEffort   string
	}{
		{"forced tool overrides budget", `"model":"claude-sonnet-4-5","max_tokens":2048,"reasoning":{"max_tokens":4096},"tool_choice":"required","tools":[{"type":"function","function":{"name":"read"}}]`, 2048, nil, ""},
		{"named tool overrides effort and budget", `"model":"claude-opus-4-8-high","max_tokens":2048,"reasoning":{"max_tokens":4096},"tool_choice":{"type":"function","name":"read"},"tools":[{"type":"function","function":{"name":"read"}}]`, 2048, nil, ""},
		{"explicit budget clamped", `"model":"claude-sonnet-4-5","max_tokens":2048,"reasoning":{"max_tokens":4096}`, 2048, &dto.Thinking{Type: "enabled", BudgetTokens: common.GetPointer(2047)}, ""},
		{"small completion limit", `"model":"claude-sonnet-4-5","max_completion_tokens":256,"reasoning_effort":"high"`, 256, &dto.Thinking{Type: "disabled"}, ""},
		{"small limit with suffix", `"model":"claude-sonnet-4-5-thinking","max_tokens":1024`, 1024, &dto.Thinking{Type: "disabled"}, ""},
		{"exclude summary", `"model":"claude-opus-4-7","max_tokens":2048,"reasoning_effort":"high","reasoning":{"exclude":true}`, 2048, &dto.Thinking{Type: "adaptive", Display: "omitted"}, "high"},
		{"adaptive effort", `"model":"claude-opus-4-8","max_tokens":2048,"reasoning_effort":"xhigh"`, 2048, &dto.Thinking{Type: "adaptive", Display: "summarized"}, "xhigh"},
		{"adaptive budget", `"model":"claude-opus-4-8","max_tokens":2048,"reasoning":{"max_tokens":4096}`, 2048, &dto.Thinking{Type: "adaptive", Display: "summarized"}, "medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.GeneralOpenAIRequest
			require.NoError(t, common.UnmarshalJsonStr(`{"messages":[{"role":"user","content":"hi"}],`+tc.fields+`}`, &req))
			out, err := RequestOpenAI2ClaudeMessage(nil, req)
			require.NoError(t, err)
			require.Equal(t, tc.wantMax, *out.MaxTokens)
			require.Equal(t, tc.wantThinking, out.Thinking)
			require.Equal(t, tc.wantEffort, out.GetEfforts())
		})
	}
}

func TestChatClaudeFinishAndThinkingUsage(t *testing.T) {
	const model = "claude-sonnet-4-6"
	for _, tc := range []struct{ reason, want string }{
		{"model_context_window_exceeded", "length"}, {"sensitive", "content_filter"}, {"pause_turn", "stop"},
	} {
		for _, stream := range []bool{false, true} {
			c, rec := newClaudeResponsesTestCtx(t, model)
			info := newClaudeResponsesTestInfo(model, nil)
			info.RelayFormat, info.IsStream, info.ShouldIncludeUsage = types.RelayFormatOpenAI, stream, true
			const usage = `{"input_tokens":12,"output_tokens":38,"output_tokens_details":{"thinking_tokens":23}}`
			resp := claudeHTTPJSONResponse(`{"type":"message","stop_reason":"` + tc.reason + `","usage":` + usage + `}`)
			if stream {
				resp = claudeHTTPSSEResponse(`{"type":"message_start","message":{"id":"m","model":"`+model+`","usage":{"input_tokens":12}}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`,
					`{"type":"message_delta","delta":{"stop_reason":"`+tc.reason+`"},"usage":`+usage+`}`, `{"type":"message_stop"}`)
			}
			_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			body := rec.Body.String()
			require.Contains(t, body, `"finish_reason":"`+tc.want+`"`)
			require.NotContains(t, body, `"reasoning_content"`)
			require.Contains(t, body, `"reasoning_tokens":23`)
			require.Contains(t, body, `"completion_tokens":38`)
			require.Contains(t, body, `"total_tokens":50`)
		}
	}
}

func TestChatClaudeThinkingUsageMergesOnlyReportedCounts(t *testing.T) {
	state := &ClaudeResponseInfo{}
	for i, event := range []string{
		`{"type":"message_start","message":{"usage":{"output_tokens_details":{"thinking_tokens":3}}}}`,
		`{"type":"message_delta","usage":{"output_tokens":8}}`,
		`{"type":"message_delta","usage":{"output_tokens_details":{"thinking_tokens":0}}}`,
	} {
		var response dto.ClaudeResponse
		require.NoError(t, common.UnmarshalJsonStr(event, &response))
		FormatClaudeResponseInfo(&response, nil, state)
		require.Equal(t, []int{3, 3, 0}[i], state.Usage.CompletionTokenDetails.ReasoningTokens)
	}
}

func TestRequestOpenAI2ClaudeMessage_ThinkingAndSampling(t *testing.T) {
	t.Run("preserves zero temperature without conflicting top_p", func(t *testing.T) {
		req := dto.GeneralOpenAIRequest{Model: "claude-sonnet-4-5", Messages: []dto.Message{{Role: "user", Content: "hi"}}, Temperature: common.GetPointer(0.0), TopP: common.GetPointer(0.9)}
		out, err := RequestOpenAI2ClaudeMessage(nil, req)
		require.NoError(t, err)
		require.Equal(t, req.Temperature, out.Temperature)
		require.Nil(t, out.TopP)
	})
	t.Run("opus 4.7 with reasoning_effort keeps adaptive thinking and clears sampling", func(t *testing.T) {
		req := dto.GeneralOpenAIRequest{
			Model:           "claude-opus-4-7",
			ReasoningEffort: "xhigh",
			Temperature:     common.GetPointer(0.6),
			TopP:            common.GetPointer(0.9),
			Messages:        []dto.Message{{Role: "user", Content: "solve"}},
		}
		out, err := RequestOpenAI2ClaudeMessage(nil, req)
		require.NoError(t, err)
		require.NotNil(t, out.Thinking)
		require.Equal(t, "adaptive", out.Thinking.Type)
		require.Equal(t, "summarized", out.Thinking.Display)
		require.Nil(t, out.Thinking.BudgetTokens)
		require.Equal(t, "xhigh", out.GetEfforts())
		require.Nil(t, out.Temperature)
		require.Nil(t, out.TopP)
	})

	t.Run("forced tool_choice disables thinking on chat path", func(t *testing.T) {
		req := dto.GeneralOpenAIRequest{
			Model:           "claude-sonnet-4-5",
			ReasoningEffort: "high",
			ToolChoice:      "required",
			Tools: []dto.ToolCallRequest{{
				Type: "function",
				Function: dto.FunctionRequest{
					Name:       "lookup",
					Parameters: map[string]any{"type": "object"},
				},
			}},
			Messages: []dto.Message{{Role: "user", Content: "call tool"}},
		}
		out, err := RequestOpenAI2ClaudeMessage(nil, req)
		require.NoError(t, err)
		require.Nil(t, out.Thinking)
	})
}
