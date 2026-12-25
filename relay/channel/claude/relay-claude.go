package claude

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/reasonmap"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	WebSearchMaxUsesLow    = 1
	WebSearchMaxUsesMedium = 5
	WebSearchMaxUsesHigh   = 10
)

func stopReasonClaude2OpenAI(reason string) string {
	return reasonmap.ClaudeStopReasonToOpenAIFinishReason(reason)
}

func maybeMarkClaudeRefusal(c *gin.Context, stopReason string) {
	if c == nil {
		return
	}
	if strings.EqualFold(stopReason, "refusal") {
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "claude_stop_reason=refusal")
	}
}

func RequestOpenAI2ClaudeMessage(c *gin.Context, textRequest dto.GeneralOpenAIRequest) (*dto.ClaudeRequest, error) {
	return requestOpenAI2ClaudeMessage(c, textRequest, make(claudeIdentifiers))
}

func requestOpenAI2ClaudeMessage(c *gin.Context, textRequest dto.GeneralOpenAIRequest, names claudeIdentifiers) (*dto.ClaudeRequest, error) {
	choice, allowed := chatToolSelection(textRequest.ToolChoice)
	claudeTools := make([]any, 0, len(textRequest.Tools))
	webSearch := textRequest.WebSearchOptions != nil && (allowed == nil || allowed["web_search"])
	if webSearch {
		names.assign("web_search")
	}
	for _, tool := range textRequest.Tools {
		if tool.Function.Name == "" || (tool.Type != "" && tool.Type != "function") {
			continue
		}
		if allowed != nil && !allowed[tool.Function.Name] {
			continue
		}
		if tool.Function.Name == "web_search" {
			webSearch = false
		}
		claudeTools = append(claudeTools, names.functionTool(tool))
	}

	// Web search tool
	// https://docs.anthropic.com/en/docs/agents-and-tools/tool-use/web-search-tool
	if webSearch {
		webSearchTool := dto.ClaudeWebSearchTool{
			Type: "web_search_20250305",
			Name: "web_search",
		}

		// 处理 user_location
		if textRequest.WebSearchOptions.UserLocation != nil {
			anthropicUserLocation := &dto.ClaudeWebSearchUserLocation{
				Type: "approximate", // 固定为 "approximate"
			}

			// 解析 UserLocation JSON
			var userLocationMap map[string]interface{}
			if err := common.Unmarshal(textRequest.WebSearchOptions.UserLocation, &userLocationMap); err == nil {
				// 检查是否有 approximate 字段
				if approximateData, ok := userLocationMap["approximate"].(map[string]interface{}); ok {
					if timezone, ok := approximateData["timezone"].(string); ok && timezone != "" {
						anthropicUserLocation.Timezone = timezone
					}
					if country, ok := approximateData["country"].(string); ok && country != "" {
						anthropicUserLocation.Country = country
					}
					if region, ok := approximateData["region"].(string); ok && region != "" {
						anthropicUserLocation.Region = region
					}
					if city, ok := approximateData["city"].(string); ok && city != "" {
						anthropicUserLocation.City = city
					}
				}
			}

			webSearchTool.UserLocation = anthropicUserLocation
		}

		// 处理 search_context_size 转换为 max_uses
		if textRequest.WebSearchOptions.SearchContextSize != "" {
			switch textRequest.WebSearchOptions.SearchContextSize {
			case "low":
				webSearchTool.MaxUses = WebSearchMaxUsesLow
			case "medium":
				webSearchTool.MaxUses = WebSearchMaxUsesMedium
			case "high":
				webSearchTool.MaxUses = WebSearchMaxUsesHigh
			}
		}

		claudeTools = append(claudeTools, &webSearchTool)
	}

	claudeRequest := dto.ClaudeRequest{
		Model:         textRequest.Model,
		ServiceTier:   common.JsonRawMessageToString(textRequest.ServiceTier),
		StopSequences: claudeStopSequences(textRequest.Stop),
		Temperature:   textRequest.Temperature,
		TopP:          textRequest.TopP,
		TopK:          textRequest.TopK,
		Metadata:      textRequest.Metadata,
	}
	maxTokens := textRequest.GetMaxTokens()
	explicitMaxTokens := maxTokens > 0
	if !explicitMaxTokens {
		maxTokens = uint(model_setting.GetClaudeSettings().GetDefaultMaxTokens(textRequest.Model))
	}
	claudeRequest.MaxTokens = &maxTokens
	if textRequest.IsStream(nil) {
		claudeRequest.Stream = common.GetPointer(true)
	}

	// 处理 tool_choice 和 parallel_tool_calls
	if len(claudeTools) > 0 {
		claudeRequest.Tools = claudeTools
		if tc := mapToolChoice(choice, textRequest.ParallelTooCalls); tc != nil {
			tc.Name = names.assign(tc.Name)
			claudeRequest.ToolChoice = tc
		}
	} else if allowed != nil {
		claudeRequest.ToolChoice = &dto.ClaudeToolChoice{Type: "none"}
	}

	var reasoning openrouter.RequestReasoning
	if textRequest.Reasoning != nil {
		if err := common.Unmarshal(textRequest.Reasoning, &reasoning); err != nil {
			return nil, err
		}
	}
	effort := textRequest.ReasoningEffort
	if effort == "" {
		effort = reasoning.Effort
	}
	var summary string
	if reasoning.Exclude || (textRequest.IncludeReasoning != nil && !*textRequest.IncludeReasoning) {
		summary = "none"
	} else if textRequest.IncludeReasoning != nil {
		summary = "auto"
	}
	applyClaudeThinkingAndSampling(&claudeRequest, effort, summary, reasoning.MaxTokens, explicitMaxTokens)

	builder := claudeInputBuilder{c: c, callIDs: make(map[string]struct{})}
	if err := builder.addChatMessages(textRequest.Messages, names); err != nil {
		return nil, err
	}
	if err := builder.finish(&claudeRequest); err != nil {
		return nil, err
	}
	applyChatResponseFormat(&claudeRequest, textRequest.ResponseFormat)
	service.EnsureClaudeMetadataUserIDFromPromptCacheKey(&claudeRequest, textRequest.PromptCacheKey)
	return &claudeRequest, nil
}

func claudeStopSequences(stop any) []string {
	var sequences []string
	switch v := stop.(type) {
	case string:
		if v != "" {
			sequences = append(sequences, v)
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				sequences = append(sequences, s)
			}
		}
	case []string:
		for _, s := range v {
			if s != "" {
				sequences = append(sequences, s)
			}
		}
	}
	return sequences
}

func ConvertChatRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.GeneralOpenAIRequest) (*dto.ClaudeRequest, error) {
	if info.ChannelMeta != nil && info.ChannelSetting.SystemPrompt != "" {
		hasSystem := false
		for _, message := range request.Messages {
			if claudeMessageRole(message.Role) == "system" {
				hasSystem = true
				break
			}
		}
		if !hasSystem || info.ChannelSetting.SystemPromptOverride {
			if hasSystem {
				common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)
			}
			prompt := dto.Message{Role: "system", Content: info.ChannelSetting.SystemPrompt}
			request.Messages = append([]dto.Message{prompt}, request.Messages...)
		}
	}
	names := make(claudeIdentifiers)
	converted, err := requestOpenAI2ClaudeMessage(c, request, names)
	if err != nil {
		return nil, err
	}
	info.ClaudeToolNames = names
	info.ReasoningEffort = converted.GetEfforts()
	if info.ReasoningEffort == "" && isClaudeThinkingActive(converted) {
		info.ReasoningEffort = request.ReasoningEffort
	}
	return converted, nil
}

func claudeToolInputSchema(parameters any) map[string]any {
	params, _ := parameters.(map[string]any)
	schema := make(map[string]any, len(params)+2)
	for key, value := range params {
		if key == "required" && value == nil {
			continue
		}
		schema[key] = value
	}
	schema["type"] = "object"
	if schema["properties"] == nil {
		schema["properties"] = map[string]any{}
	}
	return schema
}

func (b *claudeInputBuilder) addChatMessages(messages []dto.Message, names claudeIdentifiers) error {
	lastResult := make(map[string]int)
	for i, message := range messages {
		if message.Role == "tool" && message.ToolCallId != "" {
			lastResult[message.ToolCallId] = i
		}
	}
	ids := make(claudeIdentifiers)
	for _, message := range messages {
		if message.Role == "tool" && message.ToolCallId != "" {
			last, ok := lastResult[message.ToolCallId]
			if !ok {
				continue
			}
			delete(lastResult, message.ToolCallId)
			message = messages[last]
		}
		if err := b.addChatMessage(message, names, ids); err != nil {
			return err
		}
	}
	return nil
}

func (b *claudeInputBuilder) addChatMessage(message dto.Message, names, ids claudeIdentifiers) error {
	if message.Role == "tool" {
		return b.addChatToolOutput(ids.assign(message.ToolCallId), message)
	}
	blocks, err := b.chatContentBlocks(message)
	if err != nil {
		return err
	}
	role := claudeMessageRole(message.Role)
	if role == "system" {
		attachChatCacheControl(blocks, message.CacheControl)
		b.system = append(b.system, blocks...)
		return nil
	}
	if len(blocks) > 0 {
		b.switchRole(role)
		b.pendingBlocks = append(b.pendingBlocks, blocks...)
	}
	if role == "assistant" {
		for _, call := range message.ParseToolCalls() {
			if call.ID == "" || call.Function.Name == "" {
				continue
			}
			b.addToolCall(ids.assign(call.ID), names.assign(call.Function.Name), call.Function.Arguments)
			attachChatCacheControl(b.pendingBlocks, call.CacheControl)
		}
	}
	if role == b.pendingRole {
		attachChatCacheControl(b.pendingBlocks, message.CacheControl)
	}
	return nil
}

func attachChatCacheControl(blocks []dto.ClaudeMediaMessage, cache json.RawMessage) {
	if len(blocks) > 0 && len(cache) > 0 && len(blocks[len(blocks)-1].CacheControl) == 0 {
		blocks[len(blocks)-1].CacheControl = cache
	}
}

func (b *claudeInputBuilder) chatContentBlocks(message dto.Message) ([]dto.ClaudeMediaMessage, error) {
	role := claudeMessageRole(message.Role)
	var blocks []dto.ClaudeMediaMessage
	var unsupported string
	for _, part := range message.ParseContent() {
		if role == "system" && part.Type != dto.ContentTypeText {
			continue
		}
		var block dto.ClaudeMediaMessage
		var ok bool
		switch part.Type {
		case dto.ContentTypeText:
			if strings.TrimSpace(part.Text) == "" {
				attachChatCacheControl(blocks, part.CacheControl)
				continue
			}
			block = dto.ClaudeMediaMessage{Type: "text", Text: common.GetPointer(part.Text)}
			ok = true
		case dto.ContentTypeFile:
			block, ok = claudeFileBlock(b.c, part)
		case dto.ContentTypeImageURL:
			var err error
			block, ok, err = claudeImageBlock(b.c, part)
			if err != nil {
				return nil, err
			}
		}
		if !ok {
			unsupported = part.Type
			continue
		}
		block.CacheControl = part.CacheControl
		blocks = append(blocks, block)
	}
	if role == "user" && len(blocks) == 0 && unsupported != "" {
		return nil, fmt.Errorf("unsupported content part: %s", unsupported)
	}
	return blocks, nil
}

func claudeImageBlock(c *gin.Context, media dto.MediaContent) (dto.ClaudeMediaMessage, bool, error) {
	source := media.ToFileSource()
	if source == nil {
		return dto.ClaudeMediaMessage{}, false, nil
	}
	data, mimeType, err := service.GetBase64Data(c, source, "formatting image for Claude")
	if err != nil {
		return dto.ClaudeMediaMessage{}, false, fmt.Errorf("get file data failed: %w", err)
	}
	blockType := "image"
	if strings.HasPrefix(mimeType, "application/pdf") {
		blockType = "document"
	}
	return dto.ClaudeMediaMessage{
		Type:   blockType,
		Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: mimeType, Data: data},
	}, true, nil
}

func supportsClaudeOutputFormat(model string) bool {
	model, _, _ = strings.Cut(model, "[")
	name := canonicalClaudeModelName(model)
	switch name {
	case "claude-opus-4", "claude-opus-4-0", "claude-opus-4-1", "claude-sonnet-4", "claude-sonnet-4-0":
		return false
	}
	return !strings.HasPrefix(name, "claude-3") && !strings.HasPrefix(name, "claude-2") && !strings.HasPrefix(name, "claude-instant")
}

func applyChatResponseFormat(req *dto.ClaudeRequest, format *dto.ResponseFormat) {
	if format == nil || (format.Type != "json_schema" && format.Type != "json_object") {
		return
	}
	instruction := "Return only a valid JSON object, without Markdown or explanatory text."
	if format.Type == "json_schema" {
		spec := gjson.ParseBytes(format.JsonSchema)
		schema := spec.Get("schema")
		description := spec.Get("description").String()
		if schema.IsObject() && supportsClaudeOutputFormat(req.Model) {
			setClaudeOutputConfigField(req, "format", map[string]any{"type": "json_schema", "schema": json.RawMessage(schema.Raw)})
			if description == "" {
				return
			}
			instruction = "Follow the supplied JSON schema."
		} else if schema.Exists() {
			instruction = "Return only valid JSON matching this schema, without Markdown or explanatory text:\n" + schema.Raw
		}
		if name := spec.Get("name").String(); name != "" {
			instruction += "\nSchema name: " + name
		}
		if description != "" {
			instruction += "\nSchema description: " + description
		}
	}
	req.System = append(getTypedSystemEntries(req), dto.ClaudeMediaMessage{Type: "text", Text: &instruction})
}

// claudeFileBlock converts an OpenAI "file" content part into the matching Claude
// block type according to the filename extension: pdf becomes a document block,
// textual files become text blocks carrying the decoded content, and anything
// Claude cannot represent is dropped (ok=false).
func claudeFileBlock(c *gin.Context, mediaMessage dto.MediaContent) (dto.ClaudeMediaMessage, bool) {
	file := mediaMessage.GetFile()
	if file == nil || file.FileData == "" {
		return dto.ClaudeMediaMessage{}, false
	}
	ext := ""
	if dot := strings.LastIndex(file.FileName, "."); dot != -1 && dot+1 < len(file.FileName) {
		ext = strings.ToLower(file.FileName[dot+1:])
	}
	mimeType := service.GetMimeTypeByExtension(ext)
	data := file.FileData
	if uri, ok := strings.CutPrefix(data, "data:"); ok {
		header, payload, found := strings.Cut(uri, ",")
		if !found || payload == "" {
			return dto.ClaudeMediaMessage{}, false
		}
		data = payload
		if media, _, _ := strings.Cut(header, ";"); media == "application/pdf" || media == "text/plain" {
			mimeType = media
		}
	}
	switch mimeType {
	case "application/pdf":
		return dto.ClaudeMediaMessage{
			Type: "document",
			Source: &dto.ClaudeMessageSource{
				Type:      "base64",
				MediaType: "application/pdf",
				Data:      data,
			},
		}, true
	case "text/plain":
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return dto.ClaudeMediaMessage{}, false
		}
		return dto.ClaudeMediaMessage{
			Type: "text",
			Text: common.GetPointer[string](string(decoded)),
		}, true
	}
	return dto.ClaudeMediaMessage{}, false
}

func extractClaudeWebSearchResultAnnotations(content any) []dto.ChatAnnotation {
	items, ok := content.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	annotations := make([]dto.ChatAnnotation, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if typ, _ := m["type"].(string); typ != "web_search_result" {
			continue
		}
		urlStr, _ := m["url"].(string)
		urlStr = strings.TrimSpace(urlStr)
		if urlStr == "" {
			continue
		}
		if _, exists := seen[urlStr]; exists {
			continue
		}
		seen[urlStr] = struct{}{}
		title, _ := m["title"].(string)
		annotations = append(annotations, dto.ChatAnnotation{
			Type: "url_citation",
			URLCitation: &dto.ChatAnnotationURLCitation{
				URL:   urlStr,
				Title: title,
			},
		})
	}
	return annotations
}

func appendUniqueChatAnnotations(dst []dto.ChatAnnotation, seen map[string]struct{}, items ...dto.ChatAnnotation) []dto.ChatAnnotation {
	for _, item := range items {
		if item.URLCitation == nil || item.URLCitation.URL == "" {
			continue
		}
		if _, exists := seen[item.URLCitation.URL]; exists {
			continue
		}
		seen[item.URLCitation.URL] = struct{}{}
		dst = append(dst, item)
	}
	return dst
}

func (r *ClaudeResponseInfo) StreamResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.ChatCompletionsStreamResponse {
	var response dto.ChatCompletionsStreamResponse
	response.Object = "chat.completion.chunk"
	response.Model = claudeResponse.Model
	response.Choices = make([]dto.ChatCompletionsStreamResponseChoice, 0)
	blockIndex := claudeResponse.GetIndex()
	var choice dto.ChatCompletionsStreamResponseChoice
	if claudeResponse.Type == "message_start" {
		if claudeResponse.Message != nil {
			response.Id = claudeResponse.Message.Id
			response.Model = claudeResponse.Message.Model
		}
		//claudeUsage = &claudeResponse.Message.Usage
		choice.Delta.SetContentString("")
		choice.Delta.Role = "assistant"
	} else if claudeResponse.Type == "content_block_start" {
		block := claudeResponse.ContentBlock
		if block == nil {
			return nil
		}
		switch block.Type {
		case "text":
			choice.Delta.Content = block.Text
		case "server_tool_use", "thinking", "redacted_thinking":
			return nil
		case "tool_use":
			// NOTE: Claude numbers all content blocks, but Chat numbers only client tool calls.
			if r.chatTools == nil {
				r.chatTools = make(map[int]*claudeChatTool)
			}
			tool := &claudeChatTool{index: r.nextToolIndex, initialInput: block.Input}
			r.nextToolIndex++
			r.chatTools[blockIndex] = tool
			choice.Delta.ToolCalls = []dto.ToolCallResponse{{
				Index:    &tool.index,
				ID:       block.Id,
				Type:     "function",
				Function: dto.FunctionResponse{Name: block.Name},
			}}
		case "web_search_tool_result":
			choice.Delta.Annotations = extractClaudeWebSearchResultAnnotations(block.Content)
		}
	} else if claudeResponse.Type == "content_block_stop" {
		tool := r.chatTools[blockIndex]
		delete(r.chatTools, blockIndex)
		if tool == nil || tool.sentArguments {
			return nil
		}
		arguments := "{}"
		if tool.initialInput != nil {
			encoded, _ := common.Marshal(tool.initialInput)
			arguments = string(encoded)
		}
		choice.Delta.ToolCalls = tool.argumentsDelta(arguments)
	} else if claudeResponse.Type == "content_block_delta" {
		if claudeResponse.Delta != nil {
			choice.Delta.Content = claudeResponse.Delta.Text
			switch claudeResponse.Delta.Type {
			case "input_json_delta":
				tool := r.chatTools[blockIndex]
				partial := claudeResponse.Delta.PartialJson
				if tool == nil || partial == nil || *partial == "" {
					return nil
				}
				choice.Delta.Content = nil
				choice.Delta.ToolCalls = tool.argumentsDelta(*partial)
			case "signature_delta":
				return nil
			case "thinking_delta":
				choice.Delta.ReasoningContent = claudeResponse.Delta.Thinking
			case "citations_delta":
				if claudeResponse.Delta.Citation != nil && strings.TrimSpace(claudeResponse.Delta.Citation.URL) != "" {
					choice.Delta.Annotations = []dto.ChatAnnotation{
						{
							Type: "url_citation",
							URLCitation: &dto.ChatAnnotationURLCitation{
								URL:   strings.TrimSpace(claudeResponse.Delta.Citation.URL),
								Title: claudeResponse.Delta.Citation.Title,
							},
						},
					}
				}
			}
		}
	} else if claudeResponse.Type == "message_delta" {
		if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
			if reason := *claudeResponse.Delta.StopReason; reason != "null" && reason != "" {
				choice.FinishReason = common.GetPointer(stopReasonClaude2OpenAI(reason))
			}
		}
		//claudeUsage = &claudeResponse.Usage
	} else if claudeResponse.Type == "message_stop" {
		return nil
	} else {
		return nil
	}
	response.Choices = append(response.Choices, choice)

	return &response
}

func ResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.OpenAITextResponse {
	choices := make([]dto.OpenAITextResponseChoice, 0)
	fullTextResponse := dto.OpenAITextResponse{
		Id:      fmt.Sprintf("chatcmpl-%s", common.GetUUID()),
		Object:  "chat.completion",
		Created: common.GetTimestamp(),
	}
	var responseText strings.Builder
	var responseThinking string
	if len(claudeResponse.Content) > 0 && claudeResponse.Content[0].Thinking != nil {
		responseThinking = *claudeResponse.Content[0].Thinking
	}
	tools := make([]dto.ToolCallResponse, 0)
	var thinkingBuilder strings.Builder
	annotations := make([]dto.ChatAnnotation, 0)
	seenAnnotationURLs := make(map[string]struct{})

	fullTextResponse.Id = claudeResponse.Id
	for _, message := range claudeResponse.Content {
		switch message.Type {
		case "tool_use":
			args, _ := common.Marshal(message.Input)
			tools = append(tools, dto.ToolCallResponse{
				ID:   message.Id,
				Type: "function", // compatible with other OpenAI derivative applications
				Function: dto.FunctionResponse{
					Name:      message.Name,
					Arguments: string(args),
				},
			})
		case "thinking":
			// 加密的不管， 只输出明文的推理过程
			if message.Thinking != nil && *message.Thinking != "" {
				if thinkingBuilder.Len() > 0 {
					thinkingBuilder.WriteString("\n")
				}
				thinkingBuilder.WriteString(*message.Thinking)
			}
		case "text":
			responseText.WriteString(message.GetText())
			for _, citation := range message.Citations {
				urlStr := strings.TrimSpace(citation.URL)
				if urlStr == "" {
					continue
				}
				annotations = appendUniqueChatAnnotations(annotations, seenAnnotationURLs, dto.ChatAnnotation{
					Type: "url_citation",
					URLCitation: &dto.ChatAnnotationURLCitation{
						URL:   urlStr,
						Title: citation.Title,
					},
				})
			}
		case "web_search_tool_result":
			annotations = appendUniqueChatAnnotations(annotations, seenAnnotationURLs, extractClaudeWebSearchResultAnnotations(message.Content)...)
		}
	}
	choice := dto.OpenAITextResponseChoice{
		Index: 0,
		Message: dto.Message{
			Role: "assistant",
		},
		FinishReason: stopReasonClaude2OpenAI(claudeResponse.StopReason),
	}
	choice.SetStringContent(responseText.String())
	if len(responseThinking) > 0 {
		choice.ReasoningContent = &responseThinking
	}
	if len(tools) > 0 {
		choice.Message.SetToolCalls(tools)
	}
	if thinkingBuilder.Len() > 0 {
		thinkingContent := thinkingBuilder.String()
		choice.Message.ReasoningContent = &thinkingContent
	}
	if len(annotations) > 0 {
		choice.Message.Annotations = annotations
	}
	fullTextResponse.Model = claudeResponse.Model
	choices = append(choices, choice)
	fullTextResponse.Choices = choices
	return &fullTextResponse
}

type claudeChatTool struct {
	index         int
	initialInput  any
	sentArguments bool
}

func (t *claudeChatTool) argumentsDelta(fragment string) []dto.ToolCallResponse {
	t.sentArguments = true
	return []dto.ToolCallResponse{{
		Index:    &t.index,
		Type:     "function",
		Function: dto.FunctionResponse{Arguments: fragment},
	}}
}

type ClaudeResponseInfo struct {
	ResponseId    string
	Created       int64
	Model         string
	ResponseText  strings.Builder
	Usage         *dto.Usage
	Done          bool
	responses     *claudeResponsesTranscoder
	chatTools     map[int]*claudeChatTool
	nextToolIndex int
	reportedTier  string
}

func (r *ClaudeResponseInfo) recordUsageDetails(usage *dto.ClaudeUsage) {
	if details := usage.OutputTokensDetails; details != nil && details.ThinkingTokens != nil {
		r.Usage.CompletionTokenDetails.ReasoningTokens = *details.ThinkingTokens
	}
	if usage.ServiceTier != "" {
		r.reportedTier = usage.ServiceTier
	}
}

func (r *ClaudeResponseInfo) completeResponses() (string, map[string]any) {
	event, response := r.responses.complete(r.Usage)
	if r.reportedTier != "" {
		response["service_tier"] = r.reportedTier
	}
	return event, response
}

func cacheCreationTokensForOpenAIUsage(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	splitCacheCreationTokens := usage.ClaudeCacheCreation5mTokens + usage.ClaudeCacheCreation1hTokens
	if splitCacheCreationTokens == 0 {
		return usage.PromptTokensDetails.CachedCreationTokens
	}
	if usage.PromptTokensDetails.CachedCreationTokens > splitCacheCreationTokens {
		return usage.PromptTokensDetails.CachedCreationTokens
	}
	return splitCacheCreationTokens
}

func buildOpenAIStyleUsageFromClaudeUsage(usage *dto.Usage) dto.Usage {
	if usage == nil {
		return dto.Usage{}
	}
	clone := *usage
	clone.ClaudeCacheCreation5mTokens, clone.ClaudeCacheCreation1hTokens = service.NormalizeCacheCreationSplit(
		usage.PromptTokensDetails.CachedCreationTokens,
		usage.ClaudeCacheCreation5mTokens,
		usage.ClaudeCacheCreation1hTokens,
	)
	cacheCreationTokens := cacheCreationTokensForOpenAIUsage(usage)
	totalInputTokens := usage.PromptTokens + usage.PromptTokensDetails.CachedTokens + cacheCreationTokens
	clone.PromptTokensDetails.CachedCreationTokens = cacheCreationTokens
	clone.PromptTokens = totalInputTokens
	clone.InputTokens = totalInputTokens
	clone.TotalTokens = totalInputTokens + usage.CompletionTokens
	clone.UsageSemantic = "openai"
	clone.UsageSource = "anthropic"
	return clone
}

func buildMessageDeltaPatchUsage(claudeResponse *dto.ClaudeResponse, claudeInfo *ClaudeResponseInfo) *dto.ClaudeUsage {
	usage := &dto.ClaudeUsage{}
	if claudeResponse != nil && claudeResponse.Usage != nil {
		*usage = *claudeResponse.Usage
	}

	if claudeInfo == nil || claudeInfo.Usage == nil {
		return usage
	}

	if usage.InputTokens == 0 && claudeInfo.Usage.PromptTokens > 0 {
		usage.InputTokens = claudeInfo.Usage.PromptTokens
	}
	if usage.CacheReadInputTokens == 0 && claudeInfo.Usage.PromptTokensDetails.CachedTokens > 0 {
		usage.CacheReadInputTokens = claudeInfo.Usage.PromptTokensDetails.CachedTokens
	}
	if usage.CacheCreationInputTokens == 0 && claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens > 0 {
		usage.CacheCreationInputTokens = claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens
	}
	cacheCreation5m := 0
	cacheCreation1h := 0
	if usage.CacheCreation != nil {
		cacheCreation5m = usage.CacheCreation.Ephemeral5mInputTokens
		cacheCreation1h = usage.CacheCreation.Ephemeral1hInputTokens
	} else {
		cacheCreation5m = claudeInfo.Usage.ClaudeCacheCreation5mTokens
		cacheCreation1h = claudeInfo.Usage.ClaudeCacheCreation1hTokens
	}
	cacheCreation5m, cacheCreation1h = service.NormalizeCacheCreationSplit(
		usage.CacheCreationInputTokens,
		cacheCreation5m,
		cacheCreation1h,
	)
	if usage.CacheCreation == nil && (cacheCreation5m > 0 || cacheCreation1h > 0) {
		usage.CacheCreation = &dto.ClaudeCacheCreationUsage{}
	}
	if usage.CacheCreation != nil {
		usage.CacheCreation.Ephemeral5mInputTokens = cacheCreation5m
		usage.CacheCreation.Ephemeral1hInputTokens = cacheCreation1h
	}
	return usage
}

func shouldSkipClaudeMessageDeltaUsagePatch(info *relaycommon.RelayInfo) bool {
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return true
	}
	if info == nil {
		return false
	}
	return info.ChannelSetting.PassThroughBodyEnabled
}

func patchClaudeMessageDeltaUsageData(data string, usage *dto.ClaudeUsage) string {
	if data == "" || usage == nil {
		return data
	}

	data = setMessageDeltaUsageInt(data, "usage.input_tokens", usage.InputTokens)
	data = setMessageDeltaUsageInt(data, "usage.cache_read_input_tokens", usage.CacheReadInputTokens)
	data = setMessageDeltaUsageInt(data, "usage.cache_creation_input_tokens", usage.CacheCreationInputTokens)

	if usage.CacheCreation != nil {
		data = setMessageDeltaUsageInt(data, "usage.cache_creation.ephemeral_5m_input_tokens", usage.CacheCreation.Ephemeral5mInputTokens)
		data = setMessageDeltaUsageInt(data, "usage.cache_creation.ephemeral_1h_input_tokens", usage.CacheCreation.Ephemeral1hInputTokens)
	}

	return data
}

func setMessageDeltaUsageInt(data string, path string, localValue int) string {
	if localValue <= 0 {
		return data
	}

	upstreamValue := gjson.Get(data, path)
	if upstreamValue.Exists() && upstreamValue.Int() > 0 {
		return data
	}

	patchedData, err := sjson.Set(data, path, localValue)
	if err != nil {
		return data
	}
	return patchedData
}

func FormatClaudeResponseInfo(claudeResponse *dto.ClaudeResponse, oaiResponse *dto.ChatCompletionsStreamResponse, claudeInfo *ClaudeResponseInfo) bool {
	if claudeInfo == nil {
		return false
	}
	if claudeInfo.Usage == nil {
		claudeInfo.Usage = &dto.Usage{}
	}
	if claudeResponse.Type == "message_start" {
		if claudeResponse.Message != nil {
			claudeInfo.ResponseId = claudeResponse.Message.Id
			claudeInfo.Model = claudeResponse.Message.Model
		}

		// message_start, 获取usage
		if claudeResponse.Message != nil && claudeResponse.Message.Usage != nil {
			claudeInfo.Usage.PromptTokens = claudeResponse.Message.Usage.InputTokens
			claudeInfo.Usage.UsageSemantic = "anthropic"
			claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Message.Usage.CacheReadInputTokens
			claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Message.Usage.CacheCreationInputTokens
			claudeInfo.Usage.ClaudeCacheCreation5mTokens = claudeResponse.Message.Usage.GetCacheCreation5mTokens()
			claudeInfo.Usage.ClaudeCacheCreation1hTokens = claudeResponse.Message.Usage.GetCacheCreation1hTokens()
			claudeInfo.recordUsageDetails(claudeResponse.Message.Usage)
			claudeInfo.Usage.CompletionTokens = claudeResponse.Message.Usage.OutputTokens
		}
	} else if claudeResponse.Type == "content_block_delta" {
		if claudeResponse.Delta != nil {
			if claudeResponse.Delta.Text != nil {
				claudeInfo.ResponseText.WriteString(*claudeResponse.Delta.Text)
			}
			if claudeResponse.Delta.Thinking != nil {
				claudeInfo.ResponseText.WriteString(*claudeResponse.Delta.Thinking)
			}
		}
	} else if claudeResponse.Type == "message_delta" {
		// 最终的usage获取
		if claudeResponse.Usage != nil {
			claudeInfo.recordUsageDetails(claudeResponse.Usage)
			claudeInfo.Usage.UsageSemantic = "anthropic"
			if claudeResponse.Usage.InputTokens > 0 {
				// 不叠加，只取最新的
				claudeInfo.Usage.PromptTokens = claudeResponse.Usage.InputTokens
			}
			if claudeResponse.Usage.CacheReadInputTokens > 0 {
				claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Usage.CacheReadInputTokens
			}
			if claudeResponse.Usage.CacheCreationInputTokens > 0 {
				claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Usage.CacheCreationInputTokens
			}
			if cacheCreation5m := claudeResponse.Usage.GetCacheCreation5mTokens(); cacheCreation5m > 0 {
				claudeInfo.Usage.ClaudeCacheCreation5mTokens = cacheCreation5m
			}
			if cacheCreation1h := claudeResponse.Usage.GetCacheCreation1hTokens(); cacheCreation1h > 0 {
				claudeInfo.Usage.ClaudeCacheCreation1hTokens = cacheCreation1h
			}
			if claudeResponse.Usage.OutputTokens > 0 {
				claudeInfo.Usage.CompletionTokens = claudeResponse.Usage.OutputTokens
			}
			claudeInfo.Usage.TotalTokens = claudeInfo.Usage.PromptTokens + claudeInfo.Usage.CompletionTokens
		}

		// 判断是否完整
		claudeInfo.Done = true
	} else if claudeResponse.Type != "content_block_start" && claudeResponse.Type != "content_block_stop" {
		return false
	}
	if oaiResponse != nil {
		oaiResponse.Id = claudeInfo.ResponseId
		oaiResponse.Created = claudeInfo.Created
		oaiResponse.Model = claudeInfo.Model
	}
	return true
}

func decodeClaudeResponse(reader io.Reader, info *relaycommon.RelayInfo, response *dto.ClaudeResponse) error {
	if err := common.DecodeJsonUseNumber(reader, response); err != nil {
		return err
	}
	if info.RelayFormat == types.RelayFormatOpenAI {
		names := claudeIdentifiers(info.ClaudeToolNames)
		if response.ContentBlock != nil {
			names.restore(response.ContentBlock)
		}
		for i := range response.Content {
			names.restore(&response.Content[i])
		}
	}
	return nil
}

func HandleStreamResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, data string) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := decodeClaudeResponse(strings.NewReader(data), info, &claudeResponse)
	if err != nil {
		common.SysLog("error unmarshalling stream response: " + err.Error())
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
		apiErr := types.WithClaudeError(*claudeError, http.StatusInternalServerError)
		if info.RelayFormat == types.RelayFormatOpenAIResponses && claudeInfo.responses != nil && claudeInfo.responses.started {
			claudeInfo.responses.fail(claudeError.Type, claudeError.Message)
		}
		return apiErr
	}
	if claudeResponse.StopReason != "" {
		maybeMarkClaudeRefusal(c, claudeResponse.StopReason)
	}
	if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
		maybeMarkClaudeRefusal(c, *claudeResponse.Delta.StopReason)
	}
	if info.RelayFormat == types.RelayFormatClaude {
		FormatClaudeResponseInfo(&claudeResponse, nil, claudeInfo)

		if claudeResponse.Type == "message_start" {
			// message_start, 获取usage
			if claudeResponse.Message != nil && claudeResponse.Message.Model != "" {
				info.UpstreamModelName = claudeResponse.Message.Model
			}
		} else if claudeResponse.Type == "message_delta" {
			// 确保 message_delta 的 usage 包含完整的 input_tokens 和 cache 相关字段
			// 解决 AWS Bedrock 等上游返回的 message_delta 缺少这些字段的问题
			if !shouldSkipClaudeMessageDeltaUsagePatch(info) {
				data = patchClaudeMessageDeltaUsageData(data, buildMessageDeltaPatchUsage(&claudeResponse, claudeInfo))
			}
		}
		helper.ClaudeChunkData(c, claudeResponse, data)
	} else if info.RelayFormat == types.RelayFormatOpenAI {
		response := claudeInfo.StreamResponseClaude2OpenAI(&claudeResponse)

		if !FormatClaudeResponseInfo(&claudeResponse, response, claudeInfo) || response == nil {
			return nil
		}

		if claudeResponse.Type == "message_start" || claudeResponse.Type == "message_delta" {
			response.ServiceTier = claudeInfo.reportedTier
		}
		err = helper.ObjectData(c, response)
		if err != nil {
			logger.LogError(c, "send_stream_response_failed: "+err.Error())
		}
	} else if info.RelayFormat == types.RelayFormatOpenAIResponses {
		FormatClaudeResponseInfo(&claudeResponse, nil, claudeInfo)
		if claudeInfo.responses == nil {
			claudeInfo.responses = newClaudeResponsesTranscoder(c, info, true)
		}
		claudeInfo.responses.consumeEvent(&claudeResponse)
	}
	return nil
}

func HandleStreamFinalResponse(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) {
	if claudeInfo.Usage.PromptTokens == 0 {
		//上游出错
	}
	if claudeInfo.Usage.CompletionTokens == 0 || !claudeInfo.Done {
		if common.DebugEnabled {
			common.SysLog("claude response usage is not complete, maybe upstream error")
		}
		// 只补缺失字段，不整份覆盖——保留 message_start 已拿到的 cache 字段
		fallback := service.ResponseText2Usage(c, claudeInfo.ResponseText.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		if claudeInfo.Usage.CompletionTokens == 0 ||
			(!claudeInfo.Done && fallback.CompletionTokens > claudeInfo.Usage.CompletionTokens) {
			claudeInfo.Usage.CompletionTokens = fallback.CompletionTokens
		}
		if claudeInfo.Usage.PromptTokens == 0 {
			claudeInfo.Usage.PromptTokens = fallback.PromptTokens
		}
		claudeInfo.Usage.TotalTokens = claudeInfo.Usage.PromptTokens + claudeInfo.Usage.CompletionTokens
	}
	if claudeInfo.Usage != nil {
		claudeInfo.Usage.UsageSemantic = "anthropic"
	}

	if info.RelayFormat == types.RelayFormatClaude {
		//
	} else if info.RelayFormat == types.RelayFormatOpenAI {
		if info.ShouldIncludeUsage {
			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
			response := helper.GenerateFinalUsageResponse(claudeInfo.ResponseId, claudeInfo.Created, info.UpstreamModelName, openAIUsage)
			response.ServiceTier = claudeInfo.reportedTier
			err := helper.ObjectData(c, response)
			if err != nil {
				common.SysLog("send final response failed: " + err.Error())
			}
		}
		helper.Done(c)
	} else if info.RelayFormat == types.RelayFormatOpenAIResponses {
		if claudeInfo.responses != nil && claudeInfo.responses.started {
			eventType, responseObj := claudeInfo.completeResponses()
			claudeInfo.responses.emit(eventType, map[string]any{"response": responseObj})
		}
	}
}

func ClaudeStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	var err *types.NewAPIError
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		err = HandleStreamResponseData(c, info, claudeInfo, data)
		if err != nil {
			sr.Stop(err)
		}
	})
	if info.StreamStatus.IsScannerError() {
		return claudeInfo.Usage, nil
	}
	if err != nil {
		return nil, err
	}
	if info.RelayFormat == types.RelayFormatOpenAIResponses && (claudeInfo.responses == nil || !claudeInfo.responses.started) {
		return claudeInfo.Usage, types.NewOpenAIError(errors.New("empty response from Claude API"), types.ErrorCodeEmptyResponse, http.StatusInternalServerError)
	}

	HandleStreamFinalResponse(c, info, claudeInfo)
	return claudeInfo.Usage, nil
}

func HandleClaudeResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, httpResp *http.Response, data []byte) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := decodeClaudeResponse(bytes.NewReader(data), info, &claudeResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
		return types.WithClaudeError(*claudeError, http.StatusInternalServerError)
	}
	maybeMarkClaudeRefusal(c, claudeResponse.StopReason)
	if claudeInfo.Usage == nil {
		claudeInfo.Usage = &dto.Usage{}
	}
	if claudeResponse.Usage != nil {
		claudeInfo.recordUsageDetails(claudeResponse.Usage)
		claudeInfo.Usage.PromptTokens = claudeResponse.Usage.InputTokens
		claudeInfo.Usage.CompletionTokens = claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.TotalTokens = claudeResponse.Usage.InputTokens + claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.UsageSemantic = "anthropic"
		claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Usage.CacheReadInputTokens
		claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Usage.CacheCreationInputTokens
		claudeInfo.Usage.ClaudeCacheCreation5mTokens = claudeResponse.Usage.GetCacheCreation5mTokens()
		claudeInfo.Usage.ClaudeCacheCreation1hTokens = claudeResponse.Usage.GetCacheCreation1hTokens()
	}
	var responseData []byte
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		openaiResponse := ResponseClaude2OpenAI(&claudeResponse)
		openaiResponse.Usage = buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
		openaiResponse.ServiceTier = claudeInfo.reportedTier
		responseData, err = common.Marshal(openaiResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatClaude:
		responseData = data
	case types.RelayFormatOpenAIResponses:
		claudeInfo.responses = newClaudeResponsesTranscoder(c, info, false)
		claudeInfo.responses.consumeResponse(&claudeResponse)
		_, responseObj := claudeInfo.completeResponses()
		responseData, err = common.Marshal(responseObj)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	}

	if claudeResponse.Usage != nil && claudeResponse.Usage.ServerToolUse != nil && claudeResponse.Usage.ServerToolUse.WebSearchRequests > 0 {
		c.Set("claude_web_search_requests", claudeResponse.Usage.ServerToolUse.WebSearchRequests)
	}

	service.IOCopyBytesGracefully(c, httpResp, responseData)
	return nil
}

func ClaudeHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	logger.LogDebug(c, "responseBody: %s", responseBody)
	handleErr := HandleClaudeResponseData(c, info, claudeInfo, resp, responseBody)
	if handleErr != nil {
		return nil, handleErr
	}
	return claudeInfo.Usage, nil
}

func mapToolChoice(toolChoice any, parallelToolCalls *bool) *dto.ClaudeToolChoice {
	kind, _ := toolChoice.(string)
	var name string
	if ref, ok := toolChoice.(map[string]any); ok {
		kind, _ = ref["type"].(string)
		name = chatFunctionName(ref)
	}
	if kind == "" && name != "" {
		kind = "function"
	}
	disableParallel := parallelToolCalls != nil && !*parallelToolCalls
	choice := &dto.ClaudeToolChoice{Type: "auto", DisableParallelToolUse: disableParallel}
	switch kind {
	case "none":
		return &dto.ClaudeToolChoice{Type: "none"}
	case "required", "any":
		choice.Type = "any"
	case "function", "tool":
		if name == "" {
			return &dto.ClaudeToolChoice{Type: "none"}
		}
		choice.Type, choice.Name = "tool", name
	default:
		if kind != "auto" && !disableParallel {
			return nil
		}
	}
	return choice
}
