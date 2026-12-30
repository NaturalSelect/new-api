package openaicompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/samber/lo"
)

func convertChatResponseFormatToResponsesText(reqFormat *dto.ResponseFormat) json.RawMessage {
	if reqFormat == nil || strings.TrimSpace(reqFormat.Type) == "" {
		return nil
	}

	format := map[string]any{
		"type": reqFormat.Type,
	}

	if reqFormat.Type == "json_schema" && len(reqFormat.JsonSchema) > 0 {
		var chatSchema map[string]any
		if err := common.Unmarshal(reqFormat.JsonSchema, &chatSchema); err == nil {
			for key, value := range chatSchema {
				if key == "type" {
					continue
				}
				format[key] = value
			}

			if nested, ok := format["json_schema"].(map[string]any); ok {
				for key, value := range nested {
					if _, exists := format[key]; !exists {
						format[key] = value
					}
				}
				delete(format, "json_schema")
			}
		} else {
			format["json_schema"] = reqFormat.JsonSchema
		}
	}

	textRaw, _ := common.Marshal(map[string]any{
		"format": format,
	})
	return textRaw
}

func extractPromptCacheKeyFromMetadata(metadata json.RawMessage) string {
	if len(metadata) == 0 {
		return ""
	}
	var metadataMap map[string]any
	if err := common.Unmarshal(metadata, &metadataMap); err != nil {
		return ""
	}
	if promptCacheKey := strings.TrimSpace(common.Interface2String(metadataMap["prompt_cache_key"])); promptCacheKey != "" {
		return promptCacheKey
	}
	return strings.TrimSpace(common.Interface2String(metadataMap["user_id"]))
}

func promptCacheRetentionFromChatRequest(req *dto.GeneralOpenAIRequest) json.RawMessage {
	if len(req.PromptCacheRetention) > 0 {
		return req.PromptCacheRetention
	}
	if len(req.ExtraBody) == 0 {
		return nil
	}

	var extraBody map[string]json.RawMessage
	if err := common.Unmarshal(req.ExtraBody, &extraBody); err != nil {
		return nil
	}
	return extraBody["prompt_cache_retention"]
}

func ChatCompletionsRequestToResponsesRequest(req *dto.GeneralOpenAIRequest) (*dto.OpenAIResponsesRequest, error) {
	return ChatCompletionsRequestToResponsesRequestWithFileStore(req, true)
}

func ChatCompletionsRequestToResponsesRequestWithFileStore(req *dto.GeneralOpenAIRequest, allowFileIDs bool) (*dto.OpenAIResponsesRequest, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	if req.Model == "" {
		return nil, errors.New("model is required")
	}
	if lo.FromPtrOr(req.N, 1) > 1 {
		return nil, fmt.Errorf("n>1 is not supported in responses compatibility mode")
	}

	if _, err := ValidateChatTextOutput(req, "OpenAI Responses"); err != nil {
		return nil, err
	}

	var instructionsParts []string
	inputItems := make([]map[string]any, 0, len(req.Messages))

	for messageIndex, msg := range req.Messages {
		if err := ValidateChatAudioReference(msg, "OpenAI Responses"); err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", messageIndex, err)
		}
		parts, err := msg.ParseContentForConversion()
		if err != nil {
			return nil, fmt.Errorf("messages[%d] for OpenAI Responses: %w", messageIndex, err)
		}
		role := strings.TrimSpace(msg.Role)
		if role == "" {
			continue
		}

		if role != "user" {
			for partIndex, part := range parts {
				if isChatMediaPart(part.Type) {
					return nil, fmt.Errorf("messages[%d].content[%d]: %w: this message role cannot carry media to OpenAI Responses", messageIndex, partIndex, types.ErrUnsupportedMedia)
				}
			}
		}

		if role == "tool" || role == "function" {
			callID := strings.TrimSpace(msg.ToolCallId)

			var output any
			if msg.Content == nil {
				output = ""
			} else if msg.IsStringContent() {
				output = msg.StringContent()
			} else {
				if b, err := common.Marshal(msg.Content); err == nil {
					output = string(b)
				} else {
					output = fmt.Sprintf("%v", msg.Content)
				}
			}

			if callID == "" {
				inputItems = append(inputItems, map[string]any{
					"role":    "user",
					"content": fmt.Sprintf("[tool_output_missing_call_id] %v", output),
				})
				continue
			}

			inputItems = append(inputItems, map[string]any{
				"type":    "function_call_output",
				"call_id": callID,
				"output":  output,
			})
			continue
		}

		// Prefer mapping system/developer messages into `instructions`.
		if role == "system" || role == "developer" {
			if msg.Content == nil {
				continue
			}
			if msg.IsStringContent() {
				if s := strings.TrimSpace(msg.StringContent()); s != "" {
					instructionsParts = append(instructionsParts, s)
				}
				continue
			}
			var sb strings.Builder
			for _, part := range parts {
				if part.Type == dto.ContentTypeText && strings.TrimSpace(part.Text) != "" {
					if sb.Len() > 0 {
						sb.WriteString("\n")
					}
					sb.WriteString(part.Text)
				}
			}
			if s := strings.TrimSpace(sb.String()); s != "" {
				instructionsParts = append(instructionsParts, s)
			}
			continue
		}

		item := map[string]any{
			"role": role,
		}

		if msg.Content == nil {
			item["content"] = ""
			inputItems = append(inputItems, item)

			if role == "assistant" {
				for _, tc := range msg.ParseToolCalls() {
					if strings.TrimSpace(tc.ID) == "" {
						continue
					}
					if tc.Type != "" && tc.Type != "function" {
						continue
					}
					name := strings.TrimSpace(tc.Function.Name)
					if name == "" {
						continue
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      name,
						"arguments": tc.Function.Arguments,
					})
				}
			}
			continue
		}

		if msg.IsStringContent() {
			item["content"] = msg.StringContent()
			inputItems = append(inputItems, item)

			if role == "assistant" {
				for _, tc := range msg.ParseToolCalls() {
					if strings.TrimSpace(tc.ID) == "" {
						continue
					}
					if tc.Type != "" && tc.Type != "function" {
						continue
					}
					name := strings.TrimSpace(tc.Function.Name)
					if name == "" {
						continue
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      name,
						"arguments": tc.Function.Arguments,
					})
				}
			}
			continue
		}

		contentParts := make([]map[string]any, 0, len(parts))
		for partIndex, part := range parts {
			switch part.Type {
			case dto.ContentTypeText:
				textType := "input_text"
				if role == "assistant" {
					textType = "output_text"
				}
				contentParts = append(contentParts, map[string]any{
					"type": textType,
					"text": part.Text,
				})
			case dto.ContentTypeImageURL, dto.ContentTypeInputAudio, dto.ContentTypeFile, dto.ContentTypeVideoUrl:
				media, err := chatMediaToResponses(part, allowFileIDs)
				if err != nil {
					return nil, fmt.Errorf("messages[%d].content[%d] for OpenAI Responses: %w", messageIndex, partIndex, err)
				}
				contentParts = append(contentParts, media)
			default:
				contentParts = append(contentParts, map[string]any{
					"type": part.Type,
				})
			}
		}
		item["content"] = contentParts
		inputItems = append(inputItems, item)

		if role == "assistant" {
			for _, tc := range msg.ParseToolCalls() {
				if strings.TrimSpace(tc.ID) == "" {
					continue
				}
				if tc.Type != "" && tc.Type != "function" {
					continue
				}
				name := strings.TrimSpace(tc.Function.Name)
				if name == "" {
					continue
				}
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      name,
					"arguments": tc.Function.Arguments,
				})
			}
		}
	}

	inputRaw, err := common.Marshal(inputItems)
	if err != nil {
		return nil, err
	}

	var instructionsRaw json.RawMessage
	if len(instructionsParts) > 0 {
		instructions := strings.Join(instructionsParts, "\n\n")
		instructionsRaw, _ = common.Marshal(instructions)
	}

	var toolsRaw json.RawMessage
	if req.Tools != nil || req.WebSearchOptions != nil {
		tools := make([]map[string]any, 0, len(req.Tools)+1)
		hasWebSearchTool := false
		for i, tool := range req.Tools {
			switch tool.Type {
			case "image_generation", "video_read":
				return nil, fmt.Errorf("tools[%d]: %w: this hosted media tool cannot be used through Chat Completions", i, types.ErrUnsupportedMedia)
			case "function":
				tools = append(tools, map[string]any{
					"type":        "function",
					"name":        tool.Function.Name,
					"description": tool.Function.Description,
					"parameters":  tool.Function.Parameters,
				})
			default:
				if tool.Type == dto.BuildInToolWebSearchPreview || tool.Type == "web_search" {
					hasWebSearchTool = true
				}
				// Best-effort: keep original tool shape for unknown types.
				var m map[string]any
				if b, err := common.Marshal(tool); err == nil {
					_ = common.Unmarshal(b, &m)
				}
				if len(m) == 0 {
					m = map[string]any{"type": tool.Type}
				}
				tools = append(tools, m)
			}
		}
		if req.WebSearchOptions != nil && !hasWebSearchTool {
			webTool := map[string]any{
				"type": dto.BuildInToolWebSearchPreview,
			}
			if req.WebSearchOptions.SearchContextSize != "" {
				webTool["search_context_size"] = req.WebSearchOptions.SearchContextSize
			}
			if len(req.WebSearchOptions.UserLocation) > 0 {
				var loc any
				if err := common.Unmarshal(req.WebSearchOptions.UserLocation, &loc); err == nil && loc != nil {
					webTool["user_location"] = loc
				}
			}
			tools = append(tools, webTool)
		}
		if len(tools) > 0 {
			toolsRaw, _ = common.Marshal(tools)
		}
	}

	var toolChoiceRaw json.RawMessage
	if req.ToolChoice != nil {
		switch v := req.ToolChoice.(type) {
		case string:
			toolChoiceRaw, _ = common.Marshal(v)
		default:
			var m map[string]any
			if b, err := common.Marshal(v); err == nil {
				_ = common.Unmarshal(b, &m)
			}
			if m == nil {
				toolChoiceRaw, _ = common.Marshal(v)
			} else if t, _ := m["type"].(string); t == "function" {
				// Chat: {"type":"function","function":{"name":"..."}}
				// Responses: {"type":"function","name":"..."}
				if name, ok := m["name"].(string); ok && name != "" {
					toolChoiceRaw, _ = common.Marshal(map[string]any{
						"type": "function",
						"name": name,
					})
				} else if fn, ok := m["function"].(map[string]any); ok {
					if name, ok := fn["name"].(string); ok && name != "" {
						toolChoiceRaw, _ = common.Marshal(map[string]any{
							"type": "function",
							"name": name,
						})
					} else {
						toolChoiceRaw, _ = common.Marshal(v)
					}
				} else {
					toolChoiceRaw, _ = common.Marshal(v)
				}
			} else {
				toolChoiceRaw, _ = common.Marshal(v)
			}
		}
	}

	var parallelToolCallsRaw json.RawMessage
	if req.ParallelTooCalls != nil {
		parallelToolCallsRaw, _ = common.Marshal(*req.ParallelTooCalls)
	}

	textRaw := convertChatResponseFormatToResponsesText(req.ResponseFormat)

	maxOutputTokens := lo.FromPtrOr(req.MaxTokens, uint(0))
	maxCompletionTokens := lo.FromPtrOr(req.MaxCompletionTokens, uint(0))
	if maxCompletionTokens > maxOutputTokens {
		maxOutputTokens = maxCompletionTokens
	}
	// OpenAI Responses API rejects max_output_tokens < 16 when explicitly provided.
	//if maxOutputTokens > 0 && maxOutputTokens < 16 {
	//	maxOutputTokens = 16
	//}

	var topP *float64
	if req.TopP != nil {
		topP = common.GetPointer(lo.FromPtr(req.TopP))
	}

	var promptCacheKeyRaw json.RawMessage
	promptCacheKey := strings.TrimSpace(req.PromptCacheKey)
	if promptCacheKey == "" {
		promptCacheKey = extractPromptCacheKeyFromMetadata(req.Metadata)
	}
	if promptCacheKey != "" {
		promptCacheKeyRaw, _ = common.Marshal(promptCacheKey)
	}

	out := &dto.OpenAIResponsesRequest{
		Model:                req.Model,
		Input:                inputRaw,
		Instructions:         instructionsRaw,
		Stream:               req.Stream,
		Temperature:          req.Temperature,
		Text:                 textRaw,
		ToolChoice:           toolChoiceRaw,
		Tools:                toolsRaw,
		TopP:                 topP,
		User:                 req.User,
		ParallelToolCalls:    parallelToolCallsRaw,
		Store:                req.Store,
		ServiceTier:          common.JsonRawMessageToString(req.ServiceTier),
		PromptCacheKey:       promptCacheKeyRaw,
		PromptCacheRetention: promptCacheRetentionFromChatRequest(req),
		Metadata:             req.Metadata,
	}
	if req.MaxTokens != nil || req.MaxCompletionTokens != nil {
		out.MaxOutputTokens = lo.ToPtr(maxOutputTokens)
	}

	if req.ReasoningEffort != "" {
		out.Reasoning = &dto.Reasoning{
			Effort:  req.ReasoningEffort,
			Summary: "detailed",
		}
	}

	return out, nil
}
