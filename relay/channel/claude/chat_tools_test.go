package claude

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestChatClaudeAllowedTools(t *testing.T) {
	const request = `{"messages":[{"role":"user","content":"hi"}],"parallel_tool_calls":false,
		"tools":[{"type":"function","function":{"name":"db.read","strict":false}},
			{"type":"function","function":{"name":"db_read","strict":true}}],
		"web_search_options":{},"reasoning_effort":"high","tool_choice":`
	for _, tc := range []struct {
		choice, name, mode string
		strict             bool
	}{
		{`{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"type":"function","function":{"name":"db.read"}}]}}`, "db.read", "any", false},
		{`{"type":"allowed_tools","mode":"auto","tools":[{"name":"db_read"}]}`, "db_read", "auto", true},
		{`{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"name":"unknown"}]}}`, "", "none", false},
	} {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, common.UnmarshalJsonStr(request+tc.choice+`}`, &req))
		info := makeRelayInfo(false)
		copied, err := common.DeepCopy(&req)
		require.NoError(t, err)
		out, err := ConvertChatRequest(nil, info, *copied)
		require.NoError(t, err)
		require.Equal(t, &dto.ClaudeToolChoice{Type: tc.mode, DisableParallelToolUse: tc.mode != "none"}, out.ToolChoice)
		if tc.mode == "none" {
			require.Nil(t, out.Tools)
			continue
		}
		if tc.mode == "any" {
			require.Nil(t, out.Thinking)
		}
		tools := out.Tools.([]any)
		require.Len(t, tools, 1)
		tool := tools[0].(*dto.Tool)
		require.Equal(t, "db_read", tool.Name)
		require.Equal(t, tc.name, info.ClaudeToolNames[tool.Name])
		require.Equal(t, &tc.strict, tool.Strict)
	}
}

func TestChatClaudeToolHistoryIdentifiersAndNumbers(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"service_tier":"auto",
		"tools":[{"type":"function","function":{"name":"db.read"}},{"type":"function","function":{"name":"db_read"}}],
		"tool_choice":{"type":"function","function":{"name":"db_read"}},"messages":[
		{"role":"user","content":"check"},
		{"role":"assistant","tool_calls":[
			{"type":"function","id":"a:1","function":{"name":"db.read","arguments":"{\"row\":9007199254740993}"}},
			{"type":"function","id":"a_1","function":{"name":"db_read","arguments":"{} trailing"}}]},
		{"role":"tool","tool_call_id":"a:1","content":"old"},
		{"role":"tool","tool_call_id":"a_1","content":"other"},
		{"role":"tool","tool_call_id":"a:1","content":"latest"}]}`, &req))
	out, err := RequestOpenAI2ClaudeMessage(nil, req)
	require.NoError(t, err)
	tools := out.Tools.([]any)
	first, second := tools[0].(*dto.Tool).Name, tools[1].(*dto.Tool).Name
	require.NotEqual(t, first, second)
	require.Equal(t, second, out.ToolChoice.(*dto.ClaudeToolChoice).Name)
	calls := out.Messages[1].Content.([]dto.ClaudeMediaMessage)
	results := out.Messages[2].Content.([]dto.ClaudeMediaMessage)
	require.Len(t, results, 2)
	require.Equal(t, first, calls[0].Name)
	require.Equal(t, second, calls[1].Name)
	require.Equal(t, "a_1", calls[0].Id)
	require.NotEqual(t, calls[0].Id, calls[1].Id)
	require.Equal(t, calls[0].Id, results[0].ToolUseId)
	require.Equal(t, calls[1].Id, results[1].ToolUseId)
	require.Equal(t, "latest", results[0].Content)
	require.Empty(t, calls[1].Input)
	body, err := common.Marshal(out)
	require.NoError(t, err)
	body, err = relaycommon.RemoveDisabledFields(body, dto.ChannelOtherSettings{}, false)
	require.NoError(t, err)
	require.NotContains(t, string(body), "service_tier")
	require.Contains(t, string(body), `"row":9007199254740993`)
}

func TestChatClaudeToolRoundTrip(t *testing.T) {
	const model = "claude-sonnet-4-6"
	original := strings.Repeat("mcp.", 20)
	for _, stream := range []bool{true, false} {
		c, rec := newClaudeResponsesTestCtx(t, model)
		info := newClaudeResponsesTestInfo(model, nil)
		info.RelayFormat, info.IsStream = types.RelayFormatOpenAI, stream
		req := dto.GeneralOpenAIRequest{
			Model:    model,
			Messages: []dto.Message{{Role: "user", Content: "hi"}},
			Tools:    []dto.ToolCallRequest{{Type: "function", Function: dto.FunctionRequest{Name: original}}},
		}
		out, err := ConvertChatRequest(c, info, req)
		require.NoError(t, err)
		alias := out.Tools.([]any)[0].(*dto.Tool).Name
		require.Regexp(t, `^[a-zA-Z0-9_-]{1,64}$`, alias)
		block := `{"type":"tool_use","name":"` + alias + `","id":"A","input":{"row":9007199254740993}}`
		resp := claudeHTTPJSONResponse(`{"type":"message","content":[` + block + `],"stop_reason":"tool_use"}`)
		if stream {
			resp = claudeHTTPSSEResponse(`{"type":"message_start","message":{"id":"m","model":"`+model+`"}}`,
				`{"type":"content_block_start","index":0,"content_block":`+block+`}`, `{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":12}}`, `{"type":"message_stop"}`)
		}
		_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
		require.Nil(t, apiErr)
		require.Contains(t, rec.Body.String(), `"name":"`+original+`"`)
		require.Contains(t, rec.Body.String(), `"arguments":"{\"row\":9007199254740993}"`)
	}
}
