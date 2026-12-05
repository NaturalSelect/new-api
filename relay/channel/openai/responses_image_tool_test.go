package openai

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func newResponsesImageToolInfo(stream bool) *relaycommon.RelayInfo {
	info := newImageStreamInfo()
	info.IsStream = stream
	return info
}

func responsesStreamEvents(lines ...string) *http.Response {
	events := make([]imageSSEEvent, 0, len(lines))
	for _, line := range lines {
		events = append(events, imageSSEEvent{name: "responses", data: line})
	}
	return imageSSEResponse(events...)
}

func TestOaiResponsesStreamHandlerCountsImageCallsAndPreviewsAsTheyArrive(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newResponsesImageToolInfo(true)

	_, apiErr := OaiResponsesStreamHandler(c, info, responsesStreamEvents(
		`{"type":"response.image_generation_call.partial_image","partial_image_index":0}`,
		`{"type":"response.image_generation_call.partial_image","partial_image_index":1}`,
		`{"type":"response.image_generation_call.partial_image","partial_image_index":2}`,
		`{"type":"response.output_item.done","item":{"type":"image_generation_call","status":"completed","quality":"low","size":"1024x1024"}}`,
		`{"type":"response.output_item.done","item":{"type":"image_generation_call","status":"failed","quality":"high","size":"1024x1024"}}`,
	))
	require.Nil(t, apiErr)

	require.Equal(t, 3, info.ImageGenerationUsage.PartialImages)
	require.Equal(t, []relaycommon.ImageGenerationCallInfo{{Quality: "low", Size: "1024x1024"}}, info.ImageGenerationUsage.ToolCalls)
}

func TestOaiResponsesStreamHandlerFallsBackToCompletedOutputWithoutItemDone(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newResponsesImageToolInfo(true)

	_, apiErr := OaiResponsesStreamHandler(c, info, responsesStreamEvents(
		`{"type":"response.completed","response":{"output":[{"type":"image_generation_call","status":"completed","quality":"medium","size":"1536x1024"}]}}`,
	))
	require.Nil(t, apiErr)

	require.Equal(t, []relaycommon.ImageGenerationCallInfo{{Quality: "medium", Size: "1536x1024"}}, info.ImageGenerationUsage.ToolCalls)
}

func TestOaiResponsesStreamHandlerDoesNotCountCompletedOutputTwice(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newResponsesImageToolInfo(true)

	_, apiErr := OaiResponsesStreamHandler(c, info, responsesStreamEvents(
		`{"type":"response.output_item.done","item":{"type":"image_generation_call","status":"completed","quality":"low","size":"1024x1024"}}`,
		`{"type":"response.completed","response":{"output":[{"type":"image_generation_call","status":"completed","quality":"low","size":"1024x1024"}]}}`,
	))
	require.Nil(t, apiErr)

	require.Len(t, info.ImageGenerationUsage.ToolCalls, 1)
}

func TestOaiResponsesHandlerCountsEveryImageCall(t *testing.T) {
	c, _ := newViaChatTestContext()
	info := newResponsesImageToolInfo(false)

	usage, apiErr := OaiResponsesHandler(c, info, chatJSONResponse(`{
		"id":"resp_1","object":"response",
		"output":[
			{"type":"image_generation_call","status":"completed","quality":"low","size":"1024x1024"},
			{"type":"message","status":"completed","role":"assistant","content":[]},
			{"type":"image_generation_call","status":"completed","quality":"high","size":"1024x1536",
				"svg_usage":{"model":"gpt-5.2","input_tokens":10,"output_tokens":30,"total_tokens":40}}
		],
		"usage":{"input_tokens":5,"output_tokens":6,"total_tokens":11}
	}`))
	require.Nil(t, apiErr)
	require.Equal(t, &dto.Usage{PromptTokens: 5, CompletionTokens: 6, TotalTokens: 11}, usage)

	require.Equal(t, []relaycommon.ImageGenerationCallInfo{
		{Quality: "low", Size: "1024x1024"},
		{Quality: "high", Size: "1024x1536"},
	}, info.ImageGenerationUsage.ToolCalls)
	require.Equal(t, []dto.ImageSvgUsage{{Model: "gpt-5.2", InputTokens: 10, OutputTokens: 30, TotalTokens: 40}}, info.ImageGenerationUsage.SvgUsages)
}

func TestOpenaiHandlerWithUsageRecordsSvgUsage(t *testing.T) {
	c, _ := newViaChatTestContext()
	info := newImageStreamInfo()
	info.IsStream = false

	_, apiErr := OpenaiHandlerWithUsage(c, info, chatJSONResponse(`{
		"data":[{"b64_json":"PHN2Zz48L3N2Zz4="}],
		"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7},
		"svg_usage":{"model":"gpt-5.2","input_tokens":10,"output_tokens":30,"reasoning_tokens":5,"total_tokens":40}
	}`))
	require.Nil(t, apiErr)

	require.Equal(t, []dto.ImageSvgUsage{{Model: "gpt-5.2", InputTokens: 10, OutputTokens: 30, ReasoningTokens: 5, TotalTokens: 40}}, info.ImageGenerationUsage.SvgUsages)
}
