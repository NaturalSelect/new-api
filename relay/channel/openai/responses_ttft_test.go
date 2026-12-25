package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestIsResponsesTokenEvent(t *testing.T) {
	for _, event := range []string{
		`{"type":"response.metadata"}`,
		`{"type":"keepalive"}`,
		`{"type":"response.content_part.added","part":{"type":"output_text","text":""}}`,
		`{"type":"response.output_item.added","item":{"type":"function_call","name":"lookup","arguments":""}}`,
		`{"type":"response.output_item.done","item":{"type":"reasoning","encrypted_content":"opaque"}}`,
		`{"type":"response.output_item.done","item":{"type":"reasoning","summary":[{"text":false}]}}`,
		`{"type":"response.output_text.delta","delta":""}`,
		`{"type":"response.output_text.delta","delta":"x"`,
		`{"type":"response.function_call_arguments.delta"}`,
		`{"type":"response.image_generation_call.partial_image","partial_image_index":0}`,
		`{"type":"response.shell_call_output_content.delta","delta":"result"}`,
		`{"type":"response.content_part.done","part":{"text":""}}`,
	} {
		require.False(t, isResponsesTokenEvent(event), event)
	}
	for _, event := range []string{
		`{"type":"response.output_text.delta","delta":" "}`,
		`{"type":"response.reasoning_text.delta","delta":"thinking"}`,
		`{"type":"response.function_call_arguments.delta","delta":"{"}`,
		`{"type":"response.custom_tool_call_input.delta","delta":"input"}`,
		`{"type":"response.refusal.delta","delta":"no"}`,
		`{"type":"response.audio.delta","data":"AA=="}`,
		`{"type":"response.image_generation_call.partial_image","partial_image_b64":"AA=="}`,
		`{"type":"response.shell_call_command.added","command":"pwd"}`,
		`{"type":"response.output_text.done","text":"answer"}`,
		`{"type":"response.content_part.done","part":{"refusal":"no"}}`,
		`{"type":"response.output_item.done","item":{"type":"function_call","arguments":"{}"}}`,
		`{"type":"response.output_item.done","item":{"type":"custom_tool_call","input":"input"}}`,
		`{"type":"response.output_item.done","item":{"type":"reasoning","summary":[{"text":""},{"text":"summary"}]}}`,
		`{"type":"response.output_item.done","item":{"type":"reasoning","content":[{"text":"thinking"}]}}`,
		`{"type":"response.output_item.done","item":{"type":"message","content":[{"text":"answer"}]}}`,
		`{"type":"response.completed"}`,
		`{"type":"response.done"}`,
		`{"type":"response.incomplete"}`,
		`{"type":"response.failed"}`,
		`{"type":"error"}`,
	} {
		require.True(t, isResponsesTokenEvent(event), event)
	}
}

func TestResponsesStreamFirstToken(t *testing.T) {
	withStreamingTimeout(t)
	bootstrap := []string{
		`{"type":"codex.rate_limits"}`,
		`{"type":"codex.response.metadata"}`,
		`{"type":"response.created","response":{"output":[]}}`,
		`{"type":"response.in_progress"}`,
		`{"type":"response.output_item.added","item":{"type":"reasoning","encrypted_content":"opaque","summary":[],"content":[]}}`,
		`{"type":"response.reasoning_summary_part.added","part":{"type":"summary_text","text":""}}`,
	}
	withSummary := append(bootstrap, `{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`)
	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		events []string
		want   bool
	}{
		{"responses bootstrap", types.RelayFormatOpenAIResponses, bootstrap, false},
		{"responses summary", types.RelayFormatOpenAIResponses, withSummary, true},
		{"chat bootstrap", types.RelayFormatOpenAI, bootstrap, false},
		{"chat summary", types.RelayFormatOpenAI, withSummary, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newViaChatTestContext()
			info := relaycommon.GenRelayInfoResponses(c, &dto.OpenAIResponsesRequest{Stream: new(true)})
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
			info.RelayFormat = tc.format
			handler := OaiResponsesStreamHandler
			if tc.format == types.RelayFormatOpenAI {
				handler = OaiResponsesToChatStreamHandler
			}
			_, apiErr := handler(c, info, responsesStreamEvents(tc.events...))
			require.Nil(t, apiErr)
			require.Equal(t, tc.want, info.HasSendResponse())
			require.Equal(t, len(tc.events), info.ReceivedResponseCount)
			if tc.format == types.RelayFormatOpenAIResponses {
				for _, event := range tc.events {
					require.Contains(t, rec.Body.String(), event)
				}
			}
		})
	}
}

func TestChatUpstreamKeepsFirstChunkTimingForResponsesClient(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := relaycommon.GenRelayInfoResponses(c, &dto.OpenAIResponsesRequest{Stream: new(true)})
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
	resp := chatSSEResponse(`{"choices":[{"index":0,"delta":{"role":"assistant"}}]}`)
	_, apiErr := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.True(t, info.HasSendResponse())
}
