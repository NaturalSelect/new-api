package service

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	messageThreadStartEvent        = `{"type":"message_start","message":{"id":"msg_01","type":"message","role":"assistant","content":[],"model":"claude-x","usage":{"input_tokens":3,"output_tokens":1}}}`
	messageThreadStopEvent         = `{"type":"message_stop"}`
	messageThreadPingEvent         = `{"type":"ping"}`
	messageThreadErrorEvent        = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	messageThreadMessageDeltaEvent = `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":9}}`
)

func blockStartEvent(index int, block string) string {
	return fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, index, block)
}

func blockDeltaEvent(index int, delta string) string {
	return fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":%s}`, index, delta)
}

func blockStopEvent(index int) string {
	return fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, index)
}

func textDeltaEvent(index int, text string) string {
	return blockDeltaEvent(index, `{"type":"text_delta","text":"`+text+`"}`)
}

func unfinishedStream(events ...string) []string {
	return append([]string{messageThreadStartEvent}, events...)
}

func completeStream(events ...string) []string {
	return append(unfinishedStream(events...), messageThreadStopEvent)
}

func observeMessageThreadPayloads(payloads []string) *messageThreadReply {
	var reply messageThreadReply
	for _, payload := range payloads {
		reply.observe([]byte(payload))
	}
	return &reply
}

func requireMessageThreadReply(t *testing.T, reply *messageThreadReply, wantID, wantContent string) {
	t.Helper()
	messageID, message, ok := reply.message()
	require.True(t, ok)
	require.Equal(t, wantID, messageID)
	require.True(t, gjson.ValidBytes(message))
	require.Len(t, gjson.ParseBytes(message).Map(), 2)
	require.Equal(t, "assistant", gjson.GetBytes(message, "role").String())
	require.JSONEq(t, wantContent, gjson.GetBytes(message, "content").Raw)
}

func TestMessageThreadReplyRebuildsAssistantMessage(t *testing.T) {
	tests := []struct {
		name        string
		payloads    []string
		wantID      string
		wantContent string
	}{
		{
			name: "text split over several deltas",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				messageThreadPingEvent,
				textDeltaEvent(0, "Hel"),
				textDeltaEvent(0, "lo, "),
				messageThreadErrorEvent,
				textDeltaEvent(0, "wor"),
				textDeltaEvent(0, "ld"),
				blockStopEvent(0),
				messageThreadMessageDeltaEvent,
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"text","text":"Hello, world"}]`,
		},
		{
			name: "text with characters that need escaping",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockDeltaEvent(0, `{"type":"text_delta","text":"say \"hi\"\n<b>&"}`),
				blockDeltaEvent(0, `{"type":"text_delta","text":" caf\u00e9 \\ done"}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"text","text":"say \"hi\"\n<b>& café \\ done"}]`,
		},
		{
			name: "tool_use input split over partial_json fragments",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"tool_use","id":"toolu_01","name":"get_weather","input":{}}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":""}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"{\"city\":\"Par"}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"is\",\"unit\""}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":":\"c\"}"}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"tool_use","id":"toolu_01","name":"get_weather","input":{"city":"Paris","unit":"c"}}]`,
		},
		{
			name: "tool_use without fragments becomes an empty object",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"tool_use","id":"toolu_02","name":"get_time","input":{}}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"tool_use","id":"toolu_02","name":"get_time","input":{}}]`,
		},
		{
			name: "tool_use with only an empty fragment becomes an empty object",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"tool_use","id":"toolu_03","name":"get_time","input":{}}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":""}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"tool_use","id":"toolu_03","name":"get_time","input":{}}]`,
		},
		{
			name: "server_tool_use input split over fragments",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{}}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"{\"query\":"}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"\"claude\"}"}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{"query":"claude"}}]`,
		},
		{
			name: "thinking with signature",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"thinking","thinking":"","signature":""}`),
				blockDeltaEvent(0, `{"type":"thinking_delta","thinking":"Let me "}`),
				blockDeltaEvent(0, `{"type":"thinking_delta","thinking":"think."}`),
				blockDeltaEvent(0, `{"type":"signature_delta","signature":"sig_abc"}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"thinking","thinking":"Let me think.","signature":"sig_abc"}]`,
		},
		{
			name: "redacted_thinking is kept as received",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"redacted_thinking","data":"EmwKAhgBEgy3va3pzix"}`),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"redacted_thinking","data":"EmwKAhgBEgy3va3pzix"}]`,
		},
		{
			name: "citations_delta appends to the citations array",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":"","citations":null}`),
				textDeltaEvent(0, "The sky is "),
				blockDeltaEvent(0, `{"type":"citations_delta","citation":{"type":"char_location","cited_text":"blue","document_index":0,"document_title":"Sky","start_char_index":7,"end_char_index":11}}`),
				textDeltaEvent(0, "blue."),
				blockDeltaEvent(0, `{"type":"citations_delta","citation":{"type":"char_location","cited_text":"clear","document_index":1,"document_title":"Air","start_char_index":0,"end_char_index":5}}`),
				blockStopEvent(0),
			),
			wantID: "msg_01",
			wantContent: `[{"type":"text","text":"The sky is blue.","citations":[
				{"type":"char_location","cited_text":"blue","document_index":0,"document_title":"Sky","start_char_index":7,"end_char_index":11},
				{"type":"char_location","cited_text":"clear","document_index":1,"document_title":"Air","start_char_index":0,"end_char_index":5}
			]}]`,
		},
		{
			name: "web_search_tool_result arrives whole",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{}}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"{\"query\":\"go\"}"}`),
				blockStopEvent(0),
				blockStartEvent(1, `{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01","content":[{"type":"web_search_result","url":"https://example.com","title":"Example","encrypted_content":"EqgfCioIARgB","page_age":null}]}`),
				blockStopEvent(1),
				blockStartEvent(2, `{"type":"text","text":""}`),
				textDeltaEvent(2, "Found it."),
				blockStopEvent(2),
			),
			wantID: "msg_01",
			wantContent: `[
				{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{"query":"go"}},
				{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01","content":[{"type":"web_search_result","url":"https://example.com","title":"Example","encrypted_content":"EqgfCioIARgB","page_age":null}]},
				{"type":"text","text":"Found it."}
			]`,
		},
		{
			name: "blocks that stop out of order are ordered by index",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStartEvent(1, `{"type":"text","text":""}`),
				textDeltaEvent(1, "second"),
				textDeltaEvent(0, "first"),
				blockStopEvent(1),
				blockStopEvent(0),
			),
			wantID:      "msg_01",
			wantContent: `[{"type":"text","text":"first"},{"type":"text","text":"second"}]`,
		},
		{
			name: "thinking, text and tool_use in one reply",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"thinking","thinking":"","signature":""}`),
				blockDeltaEvent(0, `{"type":"thinking_delta","thinking":"hmm"}`),
				blockDeltaEvent(0, `{"type":"signature_delta","signature":"sig"}`),
				blockStopEvent(0),
				blockStartEvent(1, `{"type":"text","text":""}`),
				textDeltaEvent(1, "Checking."),
				blockStopEvent(1),
				blockStartEvent(2, `{"type":"tool_use","id":"toolu_09","name":"lookup","input":{}}`),
				blockDeltaEvent(2, `{"type":"input_json_delta","partial_json":"{\"id\":9}"}`),
				blockStopEvent(2),
			),
			wantID: "msg_01",
			wantContent: `[
				{"type":"thinking","thinking":"hmm","signature":"sig"},
				{"type":"text","text":"Checking."},
				{"type":"tool_use","id":"toolu_09","name":"lookup","input":{"id":9}}
			]`,
		},
		{
			name: "non-streaming message",
			payloads: []string{
				`{"id":"msg_plain","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"toolu_1","name":"t","input":{"a":1}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":2}}`,
			},
			wantID:      "msg_plain",
			wantContent: `[{"type":"text","text":"hi"},{"type":"tool_use","id":"toolu_1","name":"t","input":{"a":1}}]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireMessageThreadReply(t, observeMessageThreadPayloads(tt.payloads), tt.wantID, tt.wantContent)
		})
	}
}

func TestMessageThreadReplyIsNotReplayable(t *testing.T) {
	tests := []struct {
		name     string
		payloads []string
	}{
		{
			name: "unknown delta type",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				textDeltaEvent(0, "hi"),
				blockDeltaEvent(0, `{"type":"future_delta","value":"x"}`),
				blockStopEvent(0),
			),
		},
		{
			name: "missing message_stop",
			payloads: unfinishedStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				textDeltaEvent(0, "hi"),
				blockStopEvent(0),
			),
		},
		{
			name: "stream cut off by an error event",
			payloads: unfinishedStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				textDeltaEvent(0, "hi"),
				messageThreadErrorEvent,
			),
		},
		{
			name: "invalid tool input JSON",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"tool_use","id":"toolu_01","name":"t","input":{}}`),
				blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"{\"city\":"}`),
				blockStopEvent(0),
			),
		},
		{
			name: "block started but never stopped",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
				blockStartEvent(1, `{"type":"text","text":""}`),
				textDeltaEvent(1, "hi"),
			),
		},
		{
			name:     "no content blocks",
			payloads: completeStream(),
		},
		{
			name: "empty response id",
			payloads: []string{
				`{"type":"message_start","message":{"id":"","role":"assistant"}}`,
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
				messageThreadStopEvent,
			},
		},
		{
			name: "no message_start",
			payloads: []string{
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
				messageThreadStopEvent,
			},
		},
		{
			name: "delta for a block that never started",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
				textDeltaEvent(3, "lost"),
			),
		},
		{
			name: "delta after the block stopped",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
				textDeltaEvent(0, "late"),
			),
		},
		{
			name: "block started twice",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockStopEvent(0),
			),
		},
		{
			name: "citations_delta without a citation",
			payloads: completeStream(
				blockStartEvent(0, `{"type":"text","text":""}`),
				blockDeltaEvent(0, `{"type":"citations_delta"}`),
				blockStopEvent(0),
			),
		},
		{
			name: "non-streaming message without content",
			payloads: []string{
				`{"id":"msg_plain","type":"message","role":"assistant","content":[]}`,
			},
		},
		{
			name: "non-streaming message without id",
			payloads: []string{
				`{"type":"message","role":"assistant","content":[{"type":"text","text":"hi"}]}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			messageID, message, ok := observeMessageThreadPayloads(tt.payloads).message()
			require.False(t, ok)
			require.Empty(t, messageID)
			require.Empty(t, message)
		})
	}
}

func TestMessageThreadReplyZeroValueIsNotReplayable(t *testing.T) {
	var reply messageThreadReply
	_, _, ok := reply.message()
	require.False(t, ok)
}

func TestMessageThreadReplyIgnoresGarbage(t *testing.T) {
	garbage := []string{
		``,
		`not json`,
		`null`,
		`42`,
		`"text"`,
		`[]`,
		`[{"type":"message_stop"}]`,
		`{}`,
		`{"unrelated":true}`,
		`{"type":7}`,
		`{"type":"rate_limit"}`,
		`{"type":"message_stop"`,
		`{"type":"message_stop"} trailing`,
		`junk {"type":"message_stop"}`,
		`data: {"type":"message_stop"}`,
		messageThreadPingEvent,
		messageThreadErrorEvent,
		messageThreadMessageDeltaEvent,
	}

	var onlyGarbage messageThreadReply
	onlyGarbage.observe(nil)
	for _, payload := range garbage {
		onlyGarbage.observe([]byte(payload))
	}
	_, _, ok := onlyGarbage.message()
	require.False(t, ok)

	valid := completeStream(
		blockStartEvent(0, `{"type":"text","text":""}`),
		textDeltaEvent(0, "still "),
		textDeltaEvent(0, "works"),
		blockStopEvent(0),
	)
	var reply messageThreadReply
	for _, payload := range garbage {
		reply.observe([]byte(payload))
	}
	for _, payload := range valid {
		reply.observe([]byte(payload))
		for _, junk := range garbage {
			reply.observe([]byte(junk))
		}
	}
	requireMessageThreadReply(t, &reply, "msg_01", `[{"type":"text","text":"still works"}]`)
}

func TestMessageThreadReplyDoesNotRetainPayloadBuffer(t *testing.T) {
	var reply messageThreadReply
	buffer := make([]byte, 0, 4096)
	for _, payload := range completeStream(
		blockStartEvent(0, `{"type":"tool_use","id":"toolu_01","name":"t","input":{}}`),
		blockDeltaEvent(0, `{"type":"input_json_delta","partial_json":"{\"kept\":true}"}`),
		blockStopEvent(0),
	) {
		buffer = append(buffer[:0], payload...)
		reply.observe(buffer)
		for i := range buffer {
			buffer[i] = 'x'
		}
	}
	requireMessageThreadReply(t, &reply, "msg_01", `[{"type":"tool_use","id":"toolu_01","name":"t","input":{"kept":true}}]`)
}

func TestMessageThreadReplyMessageIsRepeatable(t *testing.T) {
	reply := observeMessageThreadPayloads(completeStream(
		blockStartEvent(0, `{"type":"text","text":""}`),
		textDeltaEvent(0, "hi"),
		blockStopEvent(0),
	))
	_, first, ok := reply.message()
	require.True(t, ok)
	_, second, ok := reply.message()
	require.True(t, ok)
	require.JSONEq(t, string(first), string(second))
}

func TestMessageThreadReplyLongStreamStaysLinear(t *testing.T) {
	const deltas = 50_000
	const delta = "ab"

	var reply messageThreadReply
	reply.observe([]byte(messageThreadStartEvent))
	reply.observe([]byte(blockStartEvent(0, `{"type":"text","text":""}`)))
	deltaPayload := []byte(textDeltaEvent(0, delta))

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	began := time.Now()
	for i := 0; i < deltas; i++ {
		reply.observe(deltaPayload)
	}
	reply.observe([]byte(blockStopEvent(0)))
	reply.observe([]byte(messageThreadStopEvent))
	elapsed := time.Since(began)
	runtime.ReadMemStats(&after)

	messageID, message, ok := reply.message()
	require.True(t, ok)
	require.Equal(t, "msg_01", messageID)
	require.Equal(t, strings.Repeat(delta, deltas), gjson.GetBytes(message, "content.0.text").String())

	// NOTE: rewriting the block per delta would copy about 2.5GB here, so a loose cap still separates linear from quadratic.
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20))
	require.Less(t, elapsed, 5*time.Second)
}
