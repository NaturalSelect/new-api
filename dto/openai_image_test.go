package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestImageRequestKeepsStreamGifAndSvgFields(t *testing.T) {
	raw := []byte(`{
		"model":"gpt-image-2",
		"prompt":"a cat",
		"stream":true,
		"partial_images":2,
		"output_format":"gif",
		"frame_count":4,
		"frame_duration_ms":120,
		"complexity":"high",
		"safety_identifier":"user-hash",
		"svg":{"model":"gpt-5.2","reasoning":{"effort":"low"}}
	}`)

	var req ImageRequest
	require.NoError(t, common.Unmarshal(raw, &req))
	require.True(t, req.IsStream(nil))

	encoded, err := common.Marshal(req)
	require.NoError(t, err)

	require.True(t, gjson.GetBytes(encoded, "stream").Bool())
	require.Equal(t, int64(2), gjson.GetBytes(encoded, "partial_images").Int())
	require.Equal(t, "gif", gjson.GetBytes(encoded, "output_format").String())
	require.Equal(t, int64(4), gjson.GetBytes(encoded, "frame_count").Int())
	require.Equal(t, int64(120), gjson.GetBytes(encoded, "frame_duration_ms").Int())
	require.Equal(t, "high", gjson.GetBytes(encoded, "complexity").String())
	require.Equal(t, "user-hash", gjson.GetBytes(encoded, "safety_identifier").String())
	require.Equal(t, "gpt-5.2", gjson.GetBytes(encoded, "svg.model").String())
	require.Equal(t, "low", gjson.GetBytes(encoded, "svg.reasoning.effort").String())
}

func TestImageRequestStreamFalseIsPreservedButNotStreaming(t *testing.T) {
	var req ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"gpt-image-2","prompt":"a cat","stream":false}`), &req))
	require.False(t, req.IsStream(nil))

	encoded, err := common.Marshal(req)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(encoded, "stream").Exists())
	require.False(t, gjson.GetBytes(encoded, "stream").Bool())
}

func TestImageRequestWithoutStreamOmitsStream(t *testing.T) {
	var req ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"gpt-image-2","prompt":"a cat"}`), &req))
	require.False(t, req.IsStream(nil))

	encoded, err := common.Marshal(req)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(encoded, "stream").Exists())
}

func TestResponsesOutputParsesSvgUsage(t *testing.T) {
	var out ResponsesOutput
	require.NoError(t, common.Unmarshal([]byte(`{
		"type":"image_generation_call",
		"status":"completed",
		"svg_usage":{"model":"gpt-5.2","input_tokens":10,"output_tokens":30,"reasoning_tokens":5,"total_tokens":40}
	}`), &out))

	require.NotNil(t, out.SvgUsage)
	require.Equal(t, ImageSvgUsage{Model: "gpt-5.2", InputTokens: 10, OutputTokens: 30, ReasoningTokens: 5, TotalTokens: 40}, *out.SvgUsage)
}
