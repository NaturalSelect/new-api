package constant

type EndpointType string

const (
	DeepSeekSearchModel                     = "deepseek-search"
	DeepSeekSearchPath                      = "/v1/tools/search"
	EndpointTypeDeepSeekSearch EndpointType = DeepSeekSearchModel
	DeepSeekFetchModel                      = "deepseek-fetch"
	DeepSeekFetchPath                       = "/v1/tools/fetch"
	EndpointTypeDeepSeekFetch  EndpointType = DeepSeekFetchModel
)

func DeepSeekToolPath(model string) string {
	switch model {
	case DeepSeekSearchModel:
		return DeepSeekSearchPath
	case DeepSeekFetchModel:
		return DeepSeekFetchPath
	}
	return ""
}

const (
	EndpointTypeOpenAI                EndpointType = "openai"
	EndpointTypeOpenAIResponse        EndpointType = "openai-response"
	EndpointTypeOpenAIResponseCompact EndpointType = "openai-response-compact"
	EndpointTypeAnthropic             EndpointType = "anthropic"
	EndpointTypeGemini                EndpointType = "gemini"
	EndpointTypeJinaRerank            EndpointType = "jina-rerank"
	EndpointTypeImageGeneration       EndpointType = "image-generation"
	EndpointTypeEmbeddings            EndpointType = "embeddings"
	EndpointTypeOpenAIVideo           EndpointType = "openai-video"
	EndpointTypeTypeSafe              EndpointType = "typesafe-systemone"
	EndpointTypeGeminiDecision        EndpointType = "gemini-decision"
	//EndpointTypeMidjourney     EndpointType = "midjourney-proxy"
	//EndpointTypeSuno           EndpointType = "suno-proxy"
	//EndpointTypeKling          EndpointType = "kling"
	//EndpointTypeJimeng         EndpointType = "jimeng"
)
