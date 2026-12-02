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
