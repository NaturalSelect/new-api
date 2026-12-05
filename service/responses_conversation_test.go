package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func completeResponsesConversationTurn(t *testing.T, turn *ResponsesConversationTurn, responseID string, outputItems ...string) {
	t.Helper()
	for _, item := range outputItems {
		turn.Observe([]byte(`{"type":"response.output_item.done","item":` + item + `}`))
	}
	turn.Observe([]byte(`{"type":"response.completed","response":{"id":"` + responseID + `"}}`))
}

func TestResponsesConversationExpandsCachedHistory(t *testing.T) {
	const userID = 9101
	_, first := BeginResponsesConversationTurn(userID, []byte(`{"model":"m","input":"hello"}`))
	completeResponsesConversationTurn(t, first, "resp_expand_1",
		`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`)
	responseID, ok := first.Commit()
	require.True(t, ok)
	require.Equal(t, "resp_expand_1", responseID)

	body := []byte(`{"model":"m","previous_response_id":"resp_expand_1","input":[{"type":"message","role":"user","content":"again"}]}`)
	replay, second := BeginResponsesConversationTurn(userID, body)

	require.False(t, gjson.GetBytes(replay, "previous_response_id").Exists())
	require.JSONEq(t, `[
		{"type":"message","role":"user","content":"hello"},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]},
		{"type":"message","role":"user","content":"again"}
	]`, gjson.GetBytes(replay, "input").Raw)
	require.Equal(t, "m", gjson.GetBytes(replay, "model").String())

	previousResponseID, newInput, ok := second.Continuation()
	require.True(t, ok)
	require.Equal(t, "resp_expand_1", previousResponseID)
	require.JSONEq(t, `[{"type":"message","role":"user","content":"again"}]`, string(newInput))
}

func TestResponsesConversationMissLeavesBodyUntouched(t *testing.T) {
	body := []byte(`{"previous_response_id":"resp_unknown","input":[{"type":"message","role":"user","content":"x"}]}`)
	replay, turn := BeginResponsesConversationTurn(9102, body)

	require.Equal(t, body, replay)
	_, _, ok := turn.Continuation()
	require.False(t, ok)

	completeResponsesConversationTurn(t, turn, "resp_miss_1")
	_, ok = turn.Commit()
	require.False(t, ok)
}

func TestResponsesConversationUnsupportedInputIsUnknown(t *testing.T) {
	body := []byte(`{"input":42}`)
	replay, turn := BeginResponsesConversationTurn(9103, body)

	require.Equal(t, body, replay)
	completeResponsesConversationTurn(t, turn, "resp_unsupported_1")
	_, ok := turn.Commit()
	require.False(t, ok)
}

func TestResponsesConversationIsPerUser(t *testing.T) {
	_, first := BeginResponsesConversationTurn(9104, []byte(`{"input":"secret"}`))
	completeResponsesConversationTurn(t, first, "resp_user_1")
	_, ok := first.Commit()
	require.True(t, ok)

	body := []byte(`{"previous_response_id":"resp_user_1","input":"more"}`)
	replay, other := BeginResponsesConversationTurn(9105, body)

	require.Equal(t, body, replay)
	_, _, ok = other.Continuation()
	require.False(t, ok)
}

func TestResponsesConversationIncompleteTurnKeepsPreviousResponse(t *testing.T) {
	const userID = 9106
	_, first := BeginResponsesConversationTurn(userID, []byte(`{"input":"one"}`))
	completeResponsesConversationTurn(t, first, "resp_incomplete_1")
	_, ok := first.Commit()
	require.True(t, ok)

	body := []byte(`{"previous_response_id":"resp_incomplete_1","input":"two"}`)
	_, failed := BeginResponsesConversationTurn(userID, body)
	failed.Observe([]byte(`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","content":"partial"}}`))
	failed.Observe([]byte(`{"type":"response.failed","response":{"id":"resp_incomplete_2"}}`))
	_, ok = failed.Commit()
	require.False(t, ok)

	_, retry := BeginResponsesConversationTurn(userID, body)
	_, _, ok = retry.Continuation()
	require.True(t, ok)
}

func TestResponsesConversationOnlyLatestResponseContinues(t *testing.T) {
	const userID = 9107
	_, first := BeginResponsesConversationTurn(userID, []byte(`{"input":"one"}`))
	completeResponsesConversationTurn(t, first, "resp_chain_1")
	_, ok := first.Commit()
	require.True(t, ok)

	_, second := BeginResponsesConversationTurn(userID, []byte(`{"previous_response_id":"resp_chain_1","input":"two"}`))
	completeResponsesConversationTurn(t, second, "resp_chain_2")
	_, ok = second.Commit()
	require.True(t, ok)

	_, stale := BeginResponsesConversationTurn(userID, []byte(`{"previous_response_id":"resp_chain_1","input":"x"}`))
	_, _, ok = stale.Continuation()
	require.False(t, ok)

	replay, third := BeginResponsesConversationTurn(userID, []byte(`{"previous_response_id":"resp_chain_2","input":"three"}`))
	_, _, ok = third.Continuation()
	require.True(t, ok)
	require.JSONEq(t, `[
		{"type":"message","role":"user","content":"one"},
		{"type":"message","role":"user","content":"two"},
		{"type":"message","role":"user","content":"three"}
	]`, gjson.GetBytes(replay, "input").Raw)
}

func TestResponsesConversationAbsentInputIsEmptyContinuation(t *testing.T) {
	const userID = 9108
	_, first := BeginResponsesConversationTurn(userID, []byte(`{"input":"one"}`))
	completeResponsesConversationTurn(t, first, "resp_empty_1")
	_, ok := first.Commit()
	require.True(t, ok)

	replay, second := BeginResponsesConversationTurn(userID, []byte(`{"previous_response_id":"resp_empty_1"}`))
	_, newInput, ok := second.Continuation()
	require.True(t, ok)
	require.Equal(t, "[]", string(newInput))
	require.JSONEq(t, `[{"type":"message","role":"user","content":"one"}]`, gjson.GetBytes(replay, "input").Raw)
}

func TestReplayableOutputItem(t *testing.T) {
	tests := []struct {
		name string
		item string
		want string
		keep bool
	}{
		{
			name: "message loses its id",
			item: `{"id":"msg_1","type":"message","role":"assistant","content":[]}`,
			want: `{"type":"message","role":"assistant","content":[]}`,
			keep: true,
		},
		{
			name: "function call keeps its call id",
			item: `{"id":"fc_1","type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}`,
			want: `{"type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}`,
			keep: true,
		},
		{
			name: "custom tool call loses its id",
			item: `{"id":"ctc_1","type":"custom_tool_call","call_id":"call_2","input":"x"}`,
			want: `{"type":"custom_tool_call","call_id":"call_2","input":"x"}`,
			keep: true,
		},
		{
			name: "reasoning without encrypted content is replayed as it is",
			item: `{"id":"rs_1","type":"reasoning","summary":[],"content":[{"type":"reasoning_text","text":"plan"}]}`,
			want: `{"id":"rs_1","type":"reasoning","summary":[],"content":[{"type":"reasoning_text","text":"plan"}]}`,
			keep: true,
		},
		{
			name: "reasoning with empty encrypted content is replayed as it is",
			item: `{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":""}`,
			want: `{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":""}`,
			keep: true,
		},
		{
			name: "reasoning with encrypted content loses its id",
			item: `{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"abc"}`,
			want: `{"type":"reasoning","summary":[],"encrypted_content":"abc"}`,
			keep: true,
		},
		{
			name: "other item types are kept as they are",
			item: `{"id":"ws_1","type":"web_search_call","status":"completed"}`,
			want: `{"id":"ws_1","type":"web_search_call","status":"completed"}`,
			keep: true,
		},
		{
			name: "non object is dropped",
			item: `"text"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := replayableOutputItem(gjson.Parse(tt.item))
			require.Equal(t, tt.keep, ok)
			if tt.keep {
				require.JSONEq(t, tt.want, string(got))
			}
		})
	}
}

func TestKeepResponsesConversationAliveOnMissIsNoop(t *testing.T) {
	KeepResponsesConversationAlive(9109, "resp_missing")
}
