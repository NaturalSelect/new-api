package types

type RelayFormat string

const (
	RelayFormatOpenAI                    RelayFormat = "openai"
	RelayFormatClaude                                = "claude"
	RelayFormatGemini                                = "gemini"
	RelayFormatOpenAIResponses                       = "openai_responses"
	RelayFormatOpenAIResponsesCompaction             = "openai_responses_compaction"
	RelayFormatOpenAIAudio                           = "openai_audio"
	RelayFormatOpenAIImage                           = "openai_image"
	RelayFormatOpenAIRealtime                        = "openai_realtime"
	RelayFormatRerank                                = "rerank"
	RelayFormatEmbedding                             = "embedding"
	RelayFormatTypeSafe                              = "typesafe"
	RelayFormatGeminiDecision                        = "gemini_decision"
	RelayFormatDeepSeekSearch                        = "deepseek_search"
	RelayFormatDeepSeekFetch                         = "deepseek_fetch"

	RelayFormatTask    = "task"
	RelayFormatMjProxy = "mj_proxy"
)

func (f RelayFormat) IsDeepSeekTool() bool {
	return f == RelayFormatDeepSeekSearch || f == RelayFormatDeepSeekFetch
}
