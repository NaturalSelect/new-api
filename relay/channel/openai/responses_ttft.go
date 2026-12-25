package openai

import (
	"github.com/QuantumNous/new-api/dto"
	"github.com/tidwall/gjson"
)

func isResponsesTokenEvent(data string) bool {
	if !gjson.Valid(data) {
		return false
	}
	switch gjson.Get(data, "type").Str {
	case "response.output_text.delta", "response.text.delta", "response.refusal.delta",
		"response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta",
		"response.function_call_arguments.delta", "response.custom_tool_call_input.delta",
		"response.code_interpreter_call_code.delta", "response.mcp_call_arguments.delta",
		"response.shell_call_command.delta", "response.audio.transcript.delta":
		return gjson.Get(data, "delta").Str != ""
	case "response.audio.delta":
		return gjson.Get(data, "delta").Str != "" || gjson.Get(data, "data").Str != ""
	case dto.ResponsesImageGenerationPartialImage:
		return gjson.Get(data, "partial_image_b64").Str != ""
	case "response.shell_call_command.added", "response.shell_call_command.done":
		return gjson.Get(data, "command").Str != ""
	case "response.output_text.done", "response.reasoning_summary_text.done", "response.reasoning_text.done":
		return gjson.Get(data, "text").Str != ""
	case "response.refusal.done":
		return gjson.Get(data, "refusal").Str != ""
	case "response.function_call_arguments.done", "response.mcp_call_arguments.done":
		return gjson.Get(data, "arguments").String() != ""
	case "response.custom_tool_call_input.done":
		return gjson.Get(data, "input").Str != ""
	case "response.code_interpreter_call_code.done":
		return gjson.Get(data, "code").Str != ""
	case "response.reasoning_summary_part.done":
		return gjson.Get(data, "part.text").Str != ""
	case "response.content_part.done":
		return gjson.Get(data, "part.text").Str != "" || gjson.Get(data, "part.refusal").Str != ""
	case dto.ResponsesOutputTypeItemDone:
		return responsesItemHasOutput(gjson.Get(data, "item"))
	case "response.completed", "response.done", "response.incomplete", "response.failed", "error":
		// NOTE: Some turns end without a separate output event.
		return true
	default:
		return false
	}
}

func responsesItemHasOutput(item gjson.Result) bool {
	switch item.Get("type").Str {
	case "function_call":
		return item.Get("arguments").String() != ""
	case "custom_tool_call":
		return item.Get("input").Str != ""
	case "reasoning":
		for _, field := range []string{"summary", "content"} {
			for _, part := range item.Get(field).Array() {
				if part.Get("text").Str != "" {
					return true
				}
			}
		}
	case "message":
		for _, part := range item.Get("content").Array() {
			if part.Get("text").Str != "" || part.Get("refusal").Str != "" {
				return true
			}
		}
	}
	return false
}
