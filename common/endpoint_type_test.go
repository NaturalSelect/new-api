package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/require"
)

func TestDeepSeekFetchEndpoint(t *testing.T) {
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeDeepSeekFetch}, GetEndpointTypesByChannelType(constant.ChannelTypeDeepSeek, "deepseek-fetch"))
	require.Empty(t, GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, "deepseek-fetch"))
	endpoint, ok := GetDefaultEndpointInfo(constant.EndpointTypeDeepSeekFetch)
	require.True(t, ok)
	require.Equal(t, EndpointInfo{Path: "/v1/tools/fetch", Method: "POST"}, endpoint)
}

func TestDeepSeekSearchEndpoint(t *testing.T) {
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeDeepSeekSearch}, GetEndpointTypesByChannelType(constant.ChannelTypeDeepSeek, "deepseek-search"))
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, GetEndpointTypesByChannelType(constant.ChannelTypeDeepSeek, "deepseek-chat"))
	require.Empty(t, GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, "deepseek-search"))
	endpoint, ok := GetDefaultEndpointInfo(constant.EndpointTypeDeepSeekSearch)
	require.True(t, ok)
	require.Equal(t, EndpointInfo{Path: "/v1/tools/search", Method: "POST"}, endpoint)
}

func TestGetEndpointTypesByChannelTypeGeminiSpecialModels(t *testing.T) {
	tests := []struct {
		name        string
		channelType int
		modelName   string
		want        []constant.EndpointType
	}{
		{name: "gemini decision model", channelType: constant.ChannelTypeGemini, modelName: "gemini-decision-1", want: []constant.EndpointType{constant.EndpointTypeGeminiDecision}},
		{name: "system one model on a gemini channel", channelType: constant.ChannelTypeGemini, modelName: "jev-latest", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "chat model on a gemini channel", channelType: constant.ChannelTypeGemini, modelName: "gemini-2.0-flash", want: []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}},
		{name: "vertex keeps the chat endpoints", channelType: constant.ChannelTypeVertexAi, modelName: "gemini-decision-1", want: []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI}},
		{name: "vertex claude includes responses endpoint", channelType: constant.ChannelTypeVertexAi, modelName: "claude-sonnet-4-5", want: []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}},
		{name: "anthropic includes responses endpoint", channelType: constant.ChannelTypeAnthropic, modelName: "claude-sonnet-4-5", want: []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}},
		{name: "aws includes responses endpoint", channelType: constant.ChannelTypeAws, modelName: "claude-sonnet-4-5", want: []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}},
		{name: "poe anthropic includes responses endpoint", channelType: constant.ChannelTypePoeAnthropic, modelName: "claude-sonnet-4-5", want: []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}},
		{name: "typesafe channel", channelType: constant.ChannelTypeTypeSafe, modelName: "jev-latest", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode go serves all three families", channelType: constant.ChannelTypeOpenCodeGo, modelName: "glm-5.3", want: []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse, constant.EndpointTypeAnthropic}},
		{name: "opencode zen serves all three families", channelType: constant.ChannelTypeOpenCodeZen, modelName: "claude-sonnet-5-5", want: []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse, constant.EndpointTypeAnthropic}},
		{name: "opencode zen jev model", channelType: constant.ChannelTypeOpenCodeZen, modelName: "jev-1.13", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode zen free jev model", channelType: constant.ChannelTypeOpenCodeZen, modelName: "jev-1.13-free", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode zen decision models", channelType: constant.ChannelTypeOpenCodeZen, modelName: "gpt-6-luna-decision", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode go jev model", channelType: constant.ChannelTypeOpenCodeGo, modelName: "jev-1.14", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode go decision models", channelType: constant.ChannelTypeOpenCodeGo, modelName: "gemini-decision-1", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
		{name: "opencode free serves the chat endpoint only", channelType: constant.ChannelTypeOpenCodeFree, modelName: "big-pickle", want: []constant.EndpointType{constant.EndpointTypeOpenAI}},
		{name: "opencode free jev model", channelType: constant.ChannelTypeOpenCodeFree, modelName: "jev-1.13-free", want: []constant.EndpointType{constant.EndpointTypeTypeSafe}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, GetEndpointTypesByChannelType(tt.channelType, tt.modelName))
		})
	}
}

func TestImageGenerationModelKeywordsConfigurable(t *testing.T) {
	orig := GetImageGenerationModels()
	t.Cleanup(func() {
		SetImageGenerationModels(orig)
	})

	require.True(t, IsImageGenerationModel("qwen-image-plus"))
	require.True(t, IsImageGenerationModel("z-image-turbo"))
	require.True(t, IsImageGenerationModel("seedream-4.0"))
	require.True(t, IsImageGenerationModel("nano-banana-pro"))
	require.True(t, IsImageGenerationModel("grok-imagine-v1"))
	require.False(t, IsImageGenerationModel("gpt-5"))
	require.False(t, IsImageGenerationModel("gemini-2.5-pro"))

	SetImageGenerationModels([]string{"  Custom-Art ", "prefix:draw-", "custom-art", ""})
	require.Equal(t, []string{"custom-art", "prefix:draw-"}, GetImageGenerationModels())
	require.True(t, IsImageGenerationModel("my-custom-art-v2"))
	require.True(t, IsImageGenerationModel("draw-fast"))
	require.False(t, IsImageGenerationModel("other-draw-fast"))
	require.False(t, IsImageGenerationModel("flux-pro"))

	endpoints := GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, "my-custom-art-v2")
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeImageGeneration, constant.EndpointTypeOpenAI}, endpoints)
}
