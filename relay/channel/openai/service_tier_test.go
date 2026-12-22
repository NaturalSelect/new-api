package openai

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestServiceTierFromConvertedStream(t *testing.T) {
	for _, mode := range []int{relayconstant.RelayModeChatCompletions, relayconstant.RelayModeCompletions} {
		info := &relaycommon.RelayInfo{RelayMode: mode, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamServiceTier: "priority"}}
		var tools int
		require.NoError(t, processTokenData(info, `{"service_tier":"default","choices":[]}`, &strings.Builder{}, &tools))
		require.Equal(t, "priority", info.UpstreamServiceTier)
	}
}

func TestServiceTierResponsesStreamPreservesReportedTier(t *testing.T) {
	withStreamingTimeout(t)
	c, recorder := newViaChatTestContext()
	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true}},
	}
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"priority"}`))
	resp := responsesStreamEvents(
		`{"type":"response.created","response":{"service_tier":"auto"}}`,
		`{"type":"response.in_progress","response":{"service_tier":"auto"}}`,
		`{"type":"response.completed","response":{"service_tier":"default","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
	)
	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, 12, usage.TotalTokens)
	require.Equal(t, "priority", info.UpstreamServiceTier)
	require.Contains(t, recorder.Body.String(), `"service_tier":"default"`)
	require.NotContains(t, recorder.Body.String(), `"service_tier":"priority"`)
}

func TestServiceTierResponsesToChatWire(t *testing.T) {
	withStreamingTimeout(t)
	for _, tier := range []string{"default", "priority", ""} {
		c, recorder := newViaChatTestContext()
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeResponses, ShouldIncludeUsage: true,
			ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamServiceTier: "fast"},
		}
		resp := responsesStreamEvents(`{"type":"response.completed","response":{"service_tier":"` + tier + `","usage":{"input_tokens":10,"total_tokens":10}}}`)
		_, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.Equal(t, "fast", info.UpstreamServiceTier)
		if tier == "" {
			require.NotContains(t, recorder.Body.String(), "service_tier")
		} else {
			require.Equal(t, 2, strings.Count(recorder.Body.String(), `"service_tier":"`+tier+`"`))
		}
	}
}

func TestPoeServiceTierFilterAndCapture(t *testing.T) {
	for _, allow := range []bool{false, true} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypePoeOpenAI, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: allow}}}
		body, err := relaycommon.RemoveDisabledFields([]byte(`{"extra_body":{"service_tier":"flex","other":false}}`), info.ChannelOtherSettings, false)
		require.NoError(t, err)
		info.CaptureUpstreamPricingTier(body)
		info.RecordOpenAIServiceTier("priority")
		if allow {
			require.Equal(t, "flex", info.UpstreamServiceTier)
		} else {
			require.JSONEq(t, `{"extra_body":{"other":false}}`, string(body))
			require.Empty(t, info.UpstreamServiceTier)
		}
	}
}

func TestPoeServiceTierOverrides(t *testing.T) {
	for _, tc := range []struct{ path, mode, want string }{
		{"service_tier", "set", "flex"}, {"service_tier", "delete", ""},
		{"extra_body.service_tier", "set", "flex"}, {"extra_body.service_tier", "delete", ""},
	} {
		req := &dto.GeneralOpenAIRequest{ServiceTier: []byte(`"priority"`), Messages: []dto.Message{{Role: "user", Content: "hello"}}}
		info := &relaycommon.RelayInfo{Request: req, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypePoeOpenAI, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true}, ParamOverride: map[string]any{"operations": []any{map[string]any{"path": tc.path, "mode": tc.mode, "value": "flex"}}}}}
		preview := info.PricingPreview(nil)
		preview.EstimatePricingOverride()
		converted := *req
		require.NoError(t, mergePoeUnsupportedParamsToExtraBody(&converted))
		body, err := common.Marshal(converted)
		require.NoError(t, err)
		body, err = relaycommon.ApplyParamOverrideWithRelayInfo(body, info)
		require.NoError(t, err)
		info.CaptureUpstreamPricingTier(body)
		info.RecordOpenAIServiceTier("default")
		require.Equal(t, "priority", info.RequestedServiceTier())
		require.Equal(t, tc.want, info.UpstreamServiceTier, string(body))
		require.Equal(t, tc.want, preview.UpstreamServiceTier, tc.path)
		require.NotContains(t, string(body), "priority")
		if tc.want != "" {
			require.Equal(t, 2, strings.Count(string(body), `"flex"`))
		}
	}
}

func TestServiceTierResponsesCacheWrite(t *testing.T) {
	withStreamingTimeout(t)
	const response = `{"service_tier":"default","usage":{"input_tokens":10,"output_tokens":2,"input_tokens_details":{"cached_tokens":3,"cached_creation_tokens":4}}}`
	const incomplete = `{"type":"response.incomplete","response":` + response + `}`
	for _, tc := range []struct {
		handler func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		resp    *http.Response
		mode    int
	}{
		{OaiResponsesHandler, chatJSONResponse(response), relayconstant.RelayModeResponses},
		{OaiResponsesCompactionHandler, chatJSONResponse(response), relayconstant.RelayModeResponsesCompact},
		{OaiResponsesToChatHandler, chatJSONResponse(response), relayconstant.RelayModeResponses},
		{OaiResponsesStreamHandler, responsesStreamEvents(incomplete), relayconstant.RelayModeResponses},
		{OaiResponsesToChatStreamHandler, responsesStreamEvents(incomplete), relayconstant.RelayModeResponses},
	} {
		c, _ := newViaChatTestContext()
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAI, RelayMode: tc.mode,
			ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamServiceTier: "priority"},
		}
		usage, apiErr := tc.handler(c, info, tc.resp)
		require.Nil(t, apiErr)
		require.Equal(t, 12, usage.TotalTokens)
		require.Equal(t, 3, usage.PromptTokensDetails.CachedTokens)
		require.Equal(t, 4, usage.PromptTokensDetails.CachedCreationTokens)
		require.Equal(t, "priority", info.UpstreamServiceTier)
	}
}

func TestCompatibleChannelBillsForwardedTierAndReturnsReportedTier(t *testing.T) {
	withStreamingTimeout(t)
	const response = `{"id":"resp_1","model":"gpt-6-astra","service_tier":"ultrafast","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`
	const completed = `{"type":"response.completed","response":` + response + `}`
	for _, tc := range []struct {
		name      string
		handler   func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		resp      *http.Response
		forwarded string
		reported  string
	}{
		{"chat downgrade", OpenaiHandler, chatJSONResponse(`{"service_tier":"default","usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`), "fast", "default"},
		{"chat tier before usage", OaiStreamHandler, chatSSEResponse(
			`{"service_tier":"priority","choices":[{"delta":{"content":"hi"}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
		), "", "priority"},
		{"responses", OaiResponsesHandler, chatJSONResponse(response), "auto", "ultrafast"},
		{"responses compact", OaiResponsesCompactionHandler, chatJSONResponse(response), "fast", "ultrafast"},
		{"responses stream", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"default"}}`, completed,
		), "fast", "ultrafast"},
		{"provisional standard does not replace fast", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"default"}}`,
			`{"type":"response.in_progress","response":{"service_tier":"default"}}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		), "fast", "default"},
		{"completed standard does not replace fast", OaiResponsesStreamHandler, responsesStreamEvents(
			`{"type":"response.created","response":{"service_tier":"fast"}}`,
			`{"type":"response.completed","response":{"service_tier":"default","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		), "fast", "default"},
		{"chat via responses", OaiResponsesToChatHandler, chatJSONResponse(response), "fast", "ultrafast"},
		{"chat via responses stream", OaiResponsesToChatStreamHandler, responsesStreamEvents(completed), "fast", "ultrafast"},
		{"responses via chat", OaiChatToResponsesHandler, chatJSONResponse(`{"service_tier":"economy","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`), "fast", "economy"},
		{"responses via chat stream", OaiChatToResponsesStreamHandler, chatSSEResponse(
			`{"service_tier":"priority","choices":[{"delta":{"content":"hi"}}]}`,
			`{"service_tier":"flex","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
		), "fast", "flex"},
		{"missing tier", OaiResponsesHandler, chatJSONResponse(`{"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`), "fast", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newViaChatTestContext()
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI,
				RelayMode:   relayconstant.RelayModeChatCompletions,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:          constant.ChannelTypeOpenRouter,
					ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true},
					UpstreamModelName:    "gpt-6-astra",
				},
			}
			body := `{}`
			if tc.forwarded != "" {
				body = `{"service_tier":"` + tc.forwarded + `"}`
			}
			info.CaptureUpstreamPricingTier([]byte(body))
			usage, apiErr := tc.handler(c, info, tc.resp)
			require.Nil(t, apiErr)
			require.Equal(t, 12, usage.TotalTokens)
			require.Equal(t, tc.forwarded, info.UpstreamServiceTier)
			if tc.reported == "" {
				require.NotContains(t, rec.Body.String(), "service_tier")
			} else {
				require.Contains(t, rec.Body.String(), `"service_tier":"`+tc.reported+`"`)
			}
		})
	}
}
