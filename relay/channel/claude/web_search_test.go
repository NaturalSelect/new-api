package claude

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponseClaude2OpenAIAccumulatesMultiBlockTextAndCitations(t *testing.T) {
	t.Parallel()

	part1 := "According to "
	part2 := "official docs, Go 1.24 is out."
	claudeResp := &dto.ClaudeResponse{
		Id:         "msg_web_1",
		Model:      "claude-sonnet-4-5",
		StopReason: "end_turn",
		Content: []dto.ClaudeMediaMessage{
			{
				Type: "server_tool_use",
				Id:   "srvtoolu_1",
				Name: "web_search",
			},
			{
				Type: "web_search_tool_result",
				Content: []any{
					map[string]any{
						"type":  "web_search_result",
						"url":   "https://go.dev/doc/go1.24",
						"title": "Go 1.24 Release Notes",
					},
					map[string]any{
						"type":  "web_search_result",
						"url":   "https://go.dev/blog",
						"title": "Go Blog",
					},
				},
			},
			{
				Type: "text",
				Text: &part1,
			},
			{
				Type: "text",
				Text: &part2,
				Citations: []dto.ClaudeCitation{
					{
						Type:  "web_search_result_location",
						URL:   "https://go.dev/doc/go1.24",
						Title: "Go 1.24 Release Notes",
					},
					{
						Type:  "web_search_result_location",
						URL:   "https://go.dev/dl",
						Title: "Go Downloads",
					},
				},
			},
		},
	}

	oaiResp := ResponseClaude2OpenAI(claudeResp)
	require.Len(t, oaiResp.Choices, 1)
	require.Equal(t, "According to official docs, Go 1.24 is out.", oaiResp.Choices[0].Message.StringContent())
	require.Empty(t, oaiResp.Choices[0].Message.ToolCalls)

	anns := oaiResp.Choices[0].Message.Annotations
	require.Len(t, anns, 3)
	require.Equal(t, "https://go.dev/doc/go1.24", anns[0].URLCitation.URL)
	require.Equal(t, "Go 1.24 Release Notes", anns[0].URLCitation.Title)
	require.Equal(t, "https://go.dev/blog", anns[1].URLCitation.URL)
	require.Equal(t, "https://go.dev/dl", anns[2].URLCitation.URL)
}

func TestChatClaudeStreamToolCalls(t *testing.T) {
	const model = "claude-sonnet-4-6"
	c, rec := newClaudeResponsesTestCtx(t, model)
	info := newClaudeResponsesTestInfo(model, nil)
	info.RelayFormat, info.IsStream = types.RelayFormatOpenAI, true
	resp := claudeHTTPSSEResponse(
		`{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-6","usage":{"input_tokens":12}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","name":"web_search"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"A","name":"echo","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"s\":"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"ok\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"text","text":"checking"}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"B","name":"time","input":{}}}`,
		`{"type":"content_block_delta","index":4,"delta":{"type":"input_json_delta","partial_json":""}}`,
		`{"type":"content_block_stop","index":4}`,
		`{"type":"content_block_start","index":5,"content_block":{"type":"tool_use","id":"C","name":"echo","input":{"s":"initial"}}}`,
		`{"type":"content_block_stop","index":5}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`,
		`{"type":"message_stop"}`,
	)
	_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	var indices []int
	var ids []string
	arguments := make(map[int]string)
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.Contains(line, `"tool_calls":[`) {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(strings.TrimPrefix(line, "data: "), &chunk))
		require.Equal(t, "msg_1", chunk.Id)
		call := chunk.GetFirstToolCall()
		require.NotNil(t, call)
		require.NotNil(t, call.Index)
		if call.ID != "" {
			ids = append(ids, call.ID)
		}
		indices = append(indices, *call.Index)
		arguments[*call.Index] += call.Function.Arguments
	}
	require.Equal(t, []string{"A", "B", "C"}, ids)
	require.Equal(t, []int{0, 0, 0, 1, 1, 2, 2}, indices)
	require.Equal(t, map[int]string{0: `{"s":"ok"}`, 1: `{}`, 2: `{"s":"initial"}`}, arguments)
	require.Contains(t, rec.Body.String(), `"finish_reason":"tool_calls"`)
}

func TestStreamResponseClaude2OpenAIEmitsCitationsAndSkipsServerToolUse(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
	}
	claudeInfo := &ClaudeResponseInfo{
		ResponseId: "msg_stream_1",
		Created:    1700000000,
		Model:      "claude-sonnet-4-5",
		Usage:      &dto.Usage{},
	}

	events := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"go 1.24\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://go.dev/doc/go1.24","title":"Go 1.24"}]}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://go.dev/blog","title":"Go Blog"}}}`,
	}

	for _, ev := range events {
		apiErr := HandleStreamResponseData(c, info, claudeInfo, ev)
		require.Nil(t, apiErr)
	}

	body := rec.Body.String()
	require.NotContains(t, body, `"tool_calls"`)
	require.Contains(t, body, "https://go.dev/doc/go1.24")
	require.Contains(t, body, "https://go.dev/blog")

	// Also verify StreamResponseClaude2OpenAI directly handles citations_delta.
	var deltaEvent dto.ClaudeResponse
	require.NoError(t, common.UnmarshalJsonStr(events[4], &deltaEvent))
	chunk := claudeInfo.StreamResponseClaude2OpenAI(&deltaEvent)
	require.NotNil(t, chunk)
	require.Len(t, chunk.Choices, 1)
	require.Len(t, chunk.Choices[0].Delta.Annotations, 1)
	require.Equal(t, "https://go.dev/blog", chunk.Choices[0].Delta.Annotations[0].URLCitation.URL)
}
