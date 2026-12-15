package common

import (
	"strings"

	"github.com/QuantumNous/new-api/constant"
)

// OpenCodeChannelServesSystemOne reports whether an OpenCode channel serves the model on its System One endpoint instead of a chat API.
func OpenCodeChannelServesSystemOne(channelType int, modelName string) bool {
	switch channelType {
	case constant.ChannelTypeOpenCodeFree, constant.ChannelTypeOpenCodeGo, constant.ChannelTypeOpenCodeZen:
		return strings.HasPrefix(modelName, "jev") || strings.Contains(modelName, "-decision")
	}
	return false
}

// GetEndpointTypesByChannelType 获取渠道最优先端点类型（所有的渠道都支持 OpenAI 端点）
func GetEndpointTypesByChannelType(channelType int, modelName string) []constant.EndpointType {
	if modelName == constant.DeepSeekSearchModel {
		if channelType == constant.ChannelTypeDeepSeek {
			return []constant.EndpointType{constant.EndpointTypeDeepSeekSearch}
		}
		return nil
	}
	var endpointTypes []constant.EndpointType
	switch channelType {
	case constant.ChannelTypeJina:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeJinaRerank}
	//case constant.ChannelTypeMidjourney, constant.ChannelTypeMidjourneyPlus:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeMidjourney}
	//case constant.ChannelTypeSunoAPI:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeSuno}
	//case constant.ChannelTypeKling:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeKling}
	//case constant.ChannelTypeJimeng:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeJimeng}
	case constant.ChannelTypeAws:
		fallthrough
	case constant.ChannelTypeAnthropic:
		fallthrough
	case constant.ChannelTypePoeAnthropic:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}
	case constant.ChannelTypeVertexAi:
		fallthrough
	case constant.ChannelTypeGemini:
		if channelType == constant.ChannelTypeGemini {
			// NOTE: Only Google's own endpoint serves Decisions, so Vertex AI channels keep the chat endpoints.
			if strings.HasPrefix(modelName, "gemini-decision") {
				endpointTypes = []constant.EndpointType{constant.EndpointTypeGeminiDecision}
				break
			}
			if strings.HasPrefix(modelName, "jev") {
				endpointTypes = []constant.EndpointType{constant.EndpointTypeTypeSafe}
				break
			}
		}
		endpointTypes = []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI}
		// NOTE: Gemini adaptor converts Responses requests, and Vertex AI converts them for Claude models only.
		if channelType == constant.ChannelTypeGemini || strings.HasPrefix(modelName, "claude") {
			endpointTypes = append(endpointTypes, constant.EndpointTypeOpenAIResponse)
		}
	case constant.ChannelTypeOpenRouter: // OpenRouter 只支持 OpenAI 端点
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI}
	case constant.ChannelTypeXai:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}
	case constant.ChannelTypeSora:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIVideo}
	case constant.ChannelTypeTypeSafe:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeTypeSafe}
	case constant.ChannelTypeOpenCodeFree, constant.ChannelTypeOpenCodeGo, constant.ChannelTypeOpenCodeZen:
		// NOTE: System One models have no chat endpoint.
		if OpenCodeChannelServesSystemOne(channelType, modelName) {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeTypeSafe}
			break
		}
		// NOTE: The free tier only speaks Chat Completions.
		if channelType == constant.ChannelTypeOpenCodeFree {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI}
			break
		}
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse, constant.EndpointTypeAnthropic}
	default:
		if IsOpenAIResponseOnlyModel(modelName) {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIResponse}
		} else {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI}
		}
	}
	if IsImageGenerationModel(modelName) {
		hasImageEndpoint := false
		for _, et := range endpointTypes {
			if et == constant.EndpointTypeImageGeneration {
				hasImageEndpoint = true
				break
			}
		}
		if !hasImageEndpoint {
			endpointTypes = append([]constant.EndpointType{constant.EndpointTypeImageGeneration}, endpointTypes...)
		}
	}
	return endpointTypes
}
