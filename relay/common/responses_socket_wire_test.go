package common

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestParseResponsesSocketCreateSplitsEnvelopeFromBody(t *testing.T) {
	frame := []byte(`{"type":"response.create","model":"gpt-5","input":"hi","stream_id":"lane-1","generate":false,"temperature":0}`)

	turn, body, err := ParseResponsesSocketCreate(frame, nil)
	require.NoError(t, err)

	require.Equal(t, "lane-1", turn.StreamID)
	require.NotNil(t, turn.Generate)
	require.False(t, *turn.Generate)
	require.True(t, turn.IsWarmup())

	require.False(t, gjson.GetBytes(body, "type").Exists())
	require.False(t, gjson.GetBytes(body, "stream_id").Exists())
	require.False(t, gjson.GetBytes(body, "generate").Exists())
	require.True(t, gjson.GetBytes(body, "stream").Bool())
	require.Equal(t, "gpt-5", gjson.GetBytes(body, "model").String())
	require.True(t, gjson.GetBytes(body, "temperature").Exists(), "explicit zero values must survive")
}

func TestParseResponsesSocketCreateWithoutOptionalFields(t *testing.T) {
	turn, _, err := ParseResponsesSocketCreate([]byte(`{"type":"response.create","model":"gpt-5"}`), nil)
	require.NoError(t, err)
	require.Empty(t, turn.StreamID)
	require.Nil(t, turn.Generate)
	require.False(t, turn.IsWarmup())
}

func TestParseResponsesSocketCreateRejectsInvalidFrames(t *testing.T) {
	tests := map[string]string{
		"not json":     `{"type":`,
		"wrong type":   `{"type":"response.steer","model":"gpt-5"}`,
		"missing type": `{"model":"gpt-5"}`,
		"background":   `{"type":"response.create","model":"gpt-5","background":true}`,
		"array":        `[]`,
	}
	for name, frame := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := ParseResponsesSocketCreate([]byte(frame), nil)
			require.Error(t, err)
		})
	}
}

func TestResponsesSocketBuildCreateFrameRoundTrip(t *testing.T) {
	original := []byte(`{"type":"response.create","model":"gpt-5","input":"hi","stream_id":"lane-1","generate":false}`)
	turn, body, err := ParseResponsesSocketCreate(original, nil)
	require.NoError(t, err)

	frame, err := turn.BuildCreateFrame(append([]byte(nil), body...))
	require.NoError(t, err)

	require.Equal(t, "response.create", gjson.GetBytes(frame, "type").String())
	require.Equal(t, "lane-1", gjson.GetBytes(frame, "stream_id").String())
	require.True(t, gjson.GetBytes(frame, "generate").Exists())
	require.False(t, gjson.GetBytes(frame, "generate").Bool())
	require.False(t, gjson.GetBytes(frame, "stream").Exists())
	require.Equal(t, "hi", gjson.GetBytes(frame, "input").String())
}

func TestResponsesSocketBuildCreateFrameOmitsAbsentEnvelopeFields(t *testing.T) {
	turn := &ResponsesSocketTurn{}
	frame, err := turn.BuildCreateFrame([]byte(`{"model":"gpt-5","stream":true,"stream_options":{"include_usage":true}}`))
	require.NoError(t, err)

	require.False(t, gjson.GetBytes(frame, "stream_id").Exists())
	require.False(t, gjson.GetBytes(frame, "generate").Exists())
	require.False(t, gjson.GetBytes(frame, "stream").Exists())
	require.False(t, gjson.GetBytes(frame, "stream_options").Exists())
}

func newHoldingConn(t *testing.T, heldResponseID string) *ResponsesUpstreamConn {
	t.Helper()
	url, _ := newEchoSocketServer(t)
	socket := NewResponsesUpstreamSocket()
	t.Cleanup(socket.Close)
	conn, _, err := socket.Acquire(1, "key-a", dialEchoSocket(url))
	require.NoError(t, err)
	conn.RememberResponse(heldResponseID)
	return conn
}

func TestResponsesSocketBuildFrameForWithoutContinuationIsFullFrame(t *testing.T) {
	body := []byte(`{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"stream":true}`)
	turn := &ResponsesSocketTurn{StreamID: "lane-1"}
	want, err := turn.BuildCreateFrame(body)
	require.NoError(t, err)

	frame, incremental, err := turn.BuildFrameFor(newHoldingConn(t, "resp_1"), body)
	require.NoError(t, err)
	require.False(t, incremental)
	require.Equal(t, string(want), string(frame))
}

func TestResponsesSocketBuildFrameForIncrementalWhenConnectionHoldsPreviousResponse(t *testing.T) {
	body := []byte(`{"model":"gpt-5","input":[{"role":"user","content":"one"},{"role":"assistant","content":"two"},{"role":"user","content":"three"}],"stream":true}`)
	turn := &ResponsesSocketTurn{
		StreamID: "lane-1",
		Continuation: &ResponsesSocketContinuation{
			PreviousResponseID: "resp_1",
			NewInput:           []byte(`[{"role":"user","content":"three"}]`),
		},
	}

	frame, incremental, err := turn.BuildFrameFor(newHoldingConn(t, "resp_1"), body)
	require.NoError(t, err)
	require.True(t, incremental)
	require.Equal(t, "response.create", gjson.GetBytes(frame, "type").String())
	require.Equal(t, "lane-1", gjson.GetBytes(frame, "stream_id").String())
	require.Equal(t, "gpt-5", gjson.GetBytes(frame, "model").String())
	require.False(t, gjson.GetBytes(frame, "stream").Exists())
	require.Equal(t, "resp_1", gjson.GetBytes(frame, "previous_response_id").String())
	require.Equal(t, `[{"role":"user","content":"three"}]`, gjson.GetBytes(frame, "input").Raw)
}

func TestResponsesSocketBuildFrameForFullFrameWhenConnectionHoldsOtherResponse(t *testing.T) {
	body := []byte(`{"model":"gpt-5","input":[{"role":"user","content":"one"},{"role":"user","content":"two"}],"stream":true}`)
	turn := &ResponsesSocketTurn{
		Continuation: &ResponsesSocketContinuation{
			PreviousResponseID: "resp_1",
			NewInput:           []byte(`[{"role":"user","content":"two"}]`),
		},
	}
	want, err := turn.BuildCreateFrame(body)
	require.NoError(t, err)

	for _, held := range []string{"resp_other", ""} {
		frame, incremental, err := turn.BuildFrameFor(newHoldingConn(t, held), body)
		require.NoError(t, err)
		require.False(t, incremental, "held=%q", held)
		require.Equal(t, string(want), string(frame))
		require.False(t, gjson.GetBytes(frame, "previous_response_id").Exists())
		require.Len(t, gjson.GetBytes(frame, "input").Array(), 2)
	}
}

func TestParseResponsesSocketCompletedEvent(t *testing.T) {
	responseID, ok := ParseResponsesSocketCompletedEvent([]byte(`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":1}}}`))
	require.True(t, ok)
	require.Equal(t, "resp_1", responseID)

	_, ok = ParseResponsesSocketCompletedEvent([]byte(`{"type":"response.created","response":{"id":"resp_1"}}`))
	require.False(t, ok)

	_, ok = ParseResponsesSocketCompletedEvent([]byte(`{"type":"response.completed","response":{"usage":{}}}`))
	require.False(t, ok)

	_, ok = ParseResponsesSocketCompletedEvent([]byte(`{"type":"response.completed"}`))
	require.False(t, ok)
}

func TestResponsesSocketTagEvent(t *testing.T) {
	turn := &ResponsesSocketTurn{StreamID: "lane-1"}

	tagged := turn.TagEvent([]byte(`{"type":"response.created"}`))
	require.Equal(t, "lane-1", gjson.GetBytes(tagged, "stream_id").String())

	kept := turn.TagEvent([]byte(`{"type":"response.created","stream_id":"other"}`))
	require.Equal(t, "other", gjson.GetBytes(kept, "stream_id").String())

	untagged := (&ResponsesSocketTurn{}).TagEvent([]byte(`{"type":"response.created"}`))
	require.False(t, gjson.GetBytes(untagged, "stream_id").Exists())
}

func TestResponsesSocketErrorEventRoundTrip(t *testing.T) {
	event := NewResponsesSocketErrorEvent(429, []byte(`{"type":"rate_limit","message":"slow down"}`), "lane-1")

	require.Equal(t, "lane-1", gjson.GetBytes(event, "stream_id").String())
	status, errorObject, ok := ParseResponsesSocketErrorEvent(event)
	require.True(t, ok)
	require.Equal(t, 429, status)
	require.Equal(t, "slow down", gjson.GetBytes(errorObject, "message").String())
}

func TestParseResponsesSocketErrorEventDefaultsStatus(t *testing.T) {
	status, errorObject, ok := ParseResponsesSocketErrorEvent([]byte(`{"type":"error","error":{"message":"boom"}}`))
	require.True(t, ok)
	require.Equal(t, 500, status)
	require.Equal(t, "boom", gjson.GetBytes(errorObject, "message").String())

	status, _, ok = ParseResponsesSocketErrorEvent([]byte(`{"type":"error","status":200}`))
	require.True(t, ok)
	require.Equal(t, 500, status)

	_, _, ok = ParseResponsesSocketErrorEvent([]byte(`{"type":"response.created"}`))
	require.False(t, ok)
}

func TestIsResponsesSocketTerminalEvent(t *testing.T) {
	for _, eventType := range []string{"response.completed", "response.failed", "response.incomplete", "error"} {
		require.True(t, IsResponsesSocketTerminalEvent([]byte(`{"type":"`+eventType+`"}`)), eventType)
	}
	for _, eventType := range []string{"response.created", "response.output_text.delta", ""} {
		require.False(t, IsResponsesSocketTerminalEvent([]byte(`{"type":"`+eventType+`"}`)), eventType)
	}
}
