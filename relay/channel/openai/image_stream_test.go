package openai

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/stretchr/testify/require"
)

type imageSSEEvent struct {
	name string
	data string
}

func imageSSEResponse(events ...imageSSEEvent) *http.Response {
	var buf bytes.Buffer
	for _, ev := range events {
		buf.WriteString("event: " + ev.name + "\n")
		buf.WriteString("data: " + ev.data + "\n\n")
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(&buf)}
}

func newImageStreamInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: "gpt-image-2",
		IsStream:        true,
		RelayMode:       relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "gpt-image-2",
		},
	}
}

func partialImageEvent(prefix string, index int) imageSSEEvent {
	data := `{"type":"` + prefix + `.partial_image","b64_json":"AAAA","partial_image_index":` + string(rune('0'+index)) + `,"size":"1024x1024"}`
	return imageSSEEvent{name: prefix + ".partial_image", data: data}
}

func completedImageEvent(prefix string, usage string) imageSSEEvent {
	data := `{"type":"` + prefix + `.completed","b64_json":"BBBB","size":"1024x1024"`
	if usage != "" {
		data += `,"usage":` + usage
	}
	return imageSSEEvent{name: prefix + ".completed", data: data + `}`}
}

const imageCompletedUsage = `{"input_tokens":50,"output_tokens":1200,"total_tokens":1250,"input_tokens_details":{"text_tokens":40,"image_tokens":10}}`

func TestOpenaiImageStreamHandlerForwardsEventsAndBillsCompletedUsage(t *testing.T) {
	withStreamingTimeout(t)
	c, rec := newViaChatTestContext()
	info := newImageStreamInfo()

	usage, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		partialImageEvent("image_generation", 0),
		partialImageEvent("image_generation", 1),
		completedImageEvent("image_generation", imageCompletedUsage),
	))
	require.Nil(t, apiErr)

	events := parseViaChatSSE(t, rec.Body.String())
	require.Equal(t, []string{
		"image_generation.partial_image",
		"image_generation.partial_image",
		"image_generation.completed",
	}, viaChatEventNames(events))
	require.Equal(t, "BBBB", events[2].data["b64_json"])
	require.NotContains(t, rec.Body.String(), "[DONE]")

	require.Equal(t, 50, usage.PromptTokens)
	require.Equal(t, 1200, usage.CompletionTokens)
	require.Equal(t, 1250, usage.TotalTokens)
	require.Equal(t, 40, usage.PromptTokensDetails.TextTokens)
	require.Equal(t, 10, usage.PromptTokensDetails.ImageTokens)
}

func TestOpenaiImageStreamHandlerForwardsImageEditEvents(t *testing.T) {
	withStreamingTimeout(t)
	c, rec := newViaChatTestContext()
	info := newImageStreamInfo()
	info.RelayMode = relayconstant.RelayModeImagesEdits

	usage, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		partialImageEvent("image_edit", 0),
		completedImageEvent("image_edit", imageCompletedUsage),
	))
	require.Nil(t, apiErr)

	require.Equal(t, []string{"image_edit.partial_image", "image_edit.completed"}, viaChatEventNames(parseViaChatSSE(t, rec.Body.String())))
	require.Equal(t, 1200, usage.CompletionTokens)
}

func TestOpenaiImageStreamHandlerEstimatesUsageWithoutCompletedEvent(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newImageStreamInfo()
	info.SetEstimatePromptTokens(30)

	usage, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		partialImageEvent("image_generation", 0),
		partialImageEvent("image_generation", 1),
	))
	require.Nil(t, apiErr)

	require.Equal(t, &dto.Usage{PromptTokens: 30, CompletionTokens: 200, TotalTokens: 230}, usage)
}

func TestOpenaiImageStreamHandlerSumsUsageAcrossCompletedImages(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newImageStreamInfo()

	usage, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		completedImageEvent("image_generation", imageCompletedUsage),
		completedImageEvent("image_generation", imageCompletedUsage),
	))
	require.Nil(t, apiErr)

	require.Equal(t, 100, usage.PromptTokens)
	require.Equal(t, 2400, usage.CompletionTokens)
	require.Equal(t, 2500, usage.TotalTokens)
}

func TestOpenaiImageStreamHandlerSetsImageCountForPerCallPricing(t *testing.T) {
	withStreamingTimeout(t)
	c, _ := newViaChatTestContext()
	info := newImageStreamInfo()
	info.PriceData.UsePrice = true

	_, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		completedImageEvent("image_generation", ""),
		completedImageEvent("image_generation", ""),
	))
	require.Nil(t, apiErr)

	require.Equal(t, 2.0, info.PriceData.OtherRatios["n"])
}

func TestOpenaiImageStreamHandlerPassesErrorEventsThrough(t *testing.T) {
	withStreamingTimeout(t)
	c, rec := newViaChatTestContext()
	info := newImageStreamInfo()

	_, apiErr := OpenaiImageStreamHandler(c, info, imageSSEResponse(
		imageSSEEvent{name: "error", data: `{"type":"error","error":{"message":"boom"}}`},
	))
	require.Nil(t, apiErr)
	require.Equal(t, []string{"error"}, viaChatEventNames(parseViaChatSSE(t, rec.Body.String())))
}
