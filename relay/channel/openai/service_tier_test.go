package openai

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIServiceTierFromUpstream(t *testing.T) {
	withStreamingTimeout(t)
	const response = `{"id":"resp_1","model":"gpt-6-astra","service_tier":"ultrafast","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`
	const completed = `{"type":"response.completed","response":` + response + `}`
	for _, tc := range []struct {
		name    string
		handler func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		resp    *http.Response
		want    string
	}{
		{"chat downgrade", OpenaiHandler, chatJSONResponse(`{"service_tier":"default","usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`), "default"},
		{"chat tier before usage", OaiStreamHandler, chatSSEResponse(
			`{"service_tier":"priority","choices":[{"delta":{"content":"hi"}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
		), "priority"},
		{"responses", OaiResponsesHandler, chatJSONResponse(response), "ultrafast"},
		{"responses compact", OaiResponsesCompactionHandler, chatJSONResponse(response), "ultrafast"},
		{"responses stream", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"default"}}`, completed,
		), "ultrafast"},
		{"provisional standard does not replace fast", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"default"}}`,
			`{"type":"response.in_progress","response":{"service_tier":"default"}}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		), "fast"},
		{"completed standard replaces fast", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"fast"}}`,
			`{"type":"response.completed","response":{"service_tier":"default","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		), "default"},
		{"chat via responses", OaiResponsesToChatHandler, chatJSONResponse(response), "ultrafast"},
		{"chat via responses stream", OaiResponsesToChatStreamHandler, responsesStreamEvents(completed), "ultrafast"},
		{"responses via chat", OaiChatToResponsesHandler, chatJSONResponse(`{"service_tier":"economy","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`), "economy"},
		{"responses via chat stream", OaiChatToResponsesStreamHandler, chatSSEResponse(
			`{"service_tier":"priority","choices":[{"delta":{"content":"hi"}}]}`,
			`{"service_tier":"flex","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
		), "flex"},
		{"missing tier", OaiResponsesHandler, chatJSONResponse(`{"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`), "fast"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newViaChatTestContext()
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI,
				RelayMode:   relayconstant.RelayModeChatCompletions,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:          constant.ChannelTypeOpenAI,
					ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true},
					UpstreamModelName:    "gpt-6-astra",
				},
			}
			info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"fast"}`))
			usage, apiErr := tc.handler(c, info, tc.resp)
			require.Nil(t, apiErr)
			require.Equal(t, 12, usage.TotalTokens)
			require.Equal(t, tc.want, info.UpstreamServiceTier)
		})
	}
}
