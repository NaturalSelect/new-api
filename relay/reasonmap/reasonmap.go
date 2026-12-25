package reasonmap

import (
	"strings"

	"github.com/QuantumNous/new-api/constant"
)

func ClaudeStopReasonToOpenAIFinishReason(stopReason string) string {
	switch strings.ToLower(stopReason) {
	case "max_tokens", "model_context_window_exceeded", "length":
		return "length"
	case "tool_use", "tool_calls":
		return "tool_calls"
	case "refusal", "sensitive", "content_filter":
		return constant.FinishReasonContentFilter
	default:
		return "stop"
	}
}

func OpenAIFinishReasonToClaudeStopReason(finishReason string) string {
	switch strings.ToLower(finishReason) {
	case "stop":
		return "end_turn"
	case "stop_sequence":
		return "stop_sequence"
	case "length", "max_tokens":
		return "max_tokens"
	case constant.FinishReasonContentFilter:
		return "refusal"
	case "tool_calls":
		return "tool_use"
	default:
		return finishReason
	}
}
