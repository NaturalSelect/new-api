package relay

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func ResponsesHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)
	if info.RelayMode == relayconstant.RelayModeResponsesCompact {
		if !common.APISupportsResponsesCompact(info.ApiType) {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("unsupported endpoint %q for api type %d", "/v1/responses/compact", info.ApiType),
				types.ErrorCodeInvalidRequest,
				http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(),
			)
		}
		if !info.ChannelSetting.ResponsesCompactEnabled {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("responses compact is not enabled for channel #%d", info.ChannelId),
				types.ErrorCodeResponsesCompactDisabled,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
			)
		}
	}

	var responsesReq *dto.OpenAIResponsesRequest
	switch req := info.Request.(type) {
	case *dto.OpenAIResponsesRequest:
		responsesReq = req
	case *dto.OpenAIResponsesCompactionRequest:
		responsesReq = &dto.OpenAIResponsesRequest{
			Model:              req.Model,
			Input:              req.Input,
			Instructions:       req.Instructions,
			PreviousResponseID: req.PreviousResponseID,
		}
		if req.ServiceTier != nil {
			responsesReq.ServiceTier = *req.ServiceTier
		}
	default:
		return types.NewErrorWithStatusCode(
			fmt.Errorf("invalid request type, expected dto.OpenAIResponsesRequest or dto.OpenAIResponsesCompactionRequest, got %T", info.Request),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}

	request, err := common.DeepCopy(responsesReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to GeneralOpenAIRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	helper.ResolveAutoEffort(request, info.UpstreamModelName)

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)
	conversationTurn := service.ResponsesConversationTurnFrom(c)
	conversationTurn.BeginAttempt(info, supportsUpstreamPreviousResponse(info))
	var requestBody io.Reader
	// fullConversationJSON is set only when the body sent upstream was cut down to the new input of a conversation.
	var fullConversationJSON []byte
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
		}
		requestBody = common.ReaderOnly(storage)
	} else {
		convertedRequest, err := adaptor.ConvertOpenAIResponsesRequest(c, info, *request)
		if errors.Is(err, types.ErrPreviousResponseUnsupported) {
			return types.NewPreviousResponseNotFoundError()
		}
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)
		jsonData, err := common.Marshal(convertedRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}

		// remove disabled fields for OpenAI Responses API
		jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, info.ChannelSetting.PassThroughBodyEnabled)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		if info.ChannelType == appconstant.ChannelTypeOpenAI || info.ChannelType == appconstant.ChannelTypePoeOpenAI {
			jsonData, err = relaycommon.ApplyOpenAIAutoPromptCacheRetention(jsonData, info.ChannelOtherSettings, openaichannel.ShouldServeResponsesViaChat(info))
			if err != nil {
				return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}
		}

		// apply param override
		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				return newAPIErrorFromParamOverride(err)
			}
		}
		shapedJSON, incremental, err := conversationTurn.ShapeUpstreamBody(jsonData)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		if incremental {
			fullConversationJSON = jsonData
		}
		// NOTE: A previous_response_id the gateway did not expand goes upstream as it is, which also continues there.
		info.UpstreamContinuation = relaycommon.UpstreamContinuationOf(
			conversationTurn.Continues() || relaycommon.GetResponsesSocketTurn(c.Request.Context()).Continues(),
			incremental || request.PreviousResponseID != "",
		)
		jsonData = shapedJSON
		info.CaptureUpstreamPricingTier(jsonData)
		relaycommon.ExtractUpstreamIdentity(jsonData, info)

		logger.LogDebug(c, "requestBody: %s", jsonData)
		body, size, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		defer closer.Close()
		jsonData = nil
		info.UpstreamRequestBodySize = size
		requestBody = body
	}

	resp, apiErr := sendResponsesRequest(c, info, adaptor, requestBody)
	if apiErr != nil {
		return apiErr
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	httpResp := resp
	if fullConversationJSON != nil && httpResp != nil && httpResp.StatusCode != http.StatusOK {
		var resendCloser io.Closer
		httpResp, resendCloser, newAPIError = resendRejectedContinuationInFull(c, info, adaptor, conversationTurn, httpResp, fullConversationJSON)
		if resendCloser != nil {
			defer resendCloser.Close()
		}
		if newAPIError != nil {
			return newAPIError
		}
	}
	if httpResp != nil && httpResp.StatusCode != http.StatusOK {
		newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	usageDto := usage.(*dto.Usage)
	if info.RelayMode == relayconstant.RelayModeResponsesCompact {
		originModelName := info.OriginModelName
		originPriceData := info.PriceData

		_, err := helper.ModelPriceHelper(c, info, info.GetEstimatePromptTokens(), &types.TokenCountMeta{})
		if err != nil {
			info.OriginModelName = originModelName
			info.PriceData = originPriceData
			return types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithSkipRetry(), types.ErrOptionWithStatusCode(http.StatusBadRequest))
		}
		service.PostTextConsumeQuota(c, info, usageDto, nil)

		info.OriginModelName = originModelName
		info.PriceData = originPriceData
		return nil
	}

	if strings.HasPrefix(info.OriginModelName, "gpt-4o-audio") {
		service.PostAudioConsumeQuota(c, info, usageDto, "")
	} else {
		service.PostTextConsumeQuota(c, info, usageDto, nil)
	}
	return nil
}

// sendResponsesRequest sends the converted request upstream. Turns of a Responses WebSocket session use the
// session's upstream WebSocket when the channel supports it and fall back to HTTP otherwise.
func sendResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, requestBody io.Reader) (*http.Response, *types.NewAPIError) {
	if turn := relaycommon.GetResponsesSocketTurn(c.Request.Context()); turn != nil {
		if supportsResponsesSocket(info) {
			resp, served, err := channel.DoResponsesSocketRequest(adaptor, c, info, turn, requestBody)
			if served {
				if err != nil {
					return nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
				}
				return resp, nil
			}
		}
		// NOTE: Over HTTP a warmup turn would generate a full response and be billed for it.
		if turn.IsWarmup() {
			return nil, types.NewErrorWithStatusCode(
				errors.New("generate=false requires a channel with an upstream WebSocket"),
				types.ErrorCodeInvalidRequest,
				http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(),
			)
		}
	}

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	if resp == nil {
		return nil, nil
	}
	return resp.(*http.Response), nil
}

func supportsResponsesSocket(info *relaycommon.RelayInfo) bool {
	if !info.IsStream || info.RelayMode != relayconstant.RelayModeResponses || !info.ChannelSetting.ResponsesWebSocketEnabled {
		return false
	}
	switch info.ApiType {
	case appconstant.APITypeCodex:
		return true
	case appconstant.APITypeOpenAI:
		return !openaichannel.ShouldServeResponsesViaChat(info)
	}
	return false
}

// supportsUpstreamPreviousResponse reports whether the upstream of this attempt keeps a response and continues it from previous_response_id over HTTP.
func supportsUpstreamPreviousResponse(info *relaycommon.RelayInfo) bool {
	return info.ChannelSetting.ResponsesPreviousResponseEnabled &&
		info.RelayMode == relayconstant.RelayModeResponses &&
		info.ApiType == appconstant.APITypeOpenAI &&
		!openaichannel.ShouldServeResponsesViaChat(info) &&
		!model_setting.GetGlobalSettings().PassThroughRequestEnabled &&
		!info.ChannelSetting.PassThroughBodyEnabled
}
