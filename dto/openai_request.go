package dto

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

type ResponseFormat struct {
	Type       string          `json:"type,omitempty"`
	JsonSchema json.RawMessage `json:"json_schema,omitempty"`
}

type FormatJsonSchema struct {
	Description string          `json:"description,omitempty"`
	Name        string          `json:"name"`
	Schema      any             `json:"schema,omitempty"`
	Strict      json.RawMessage `json:"strict,omitempty"`
}

// GeneralOpenAIRequest represents a general request structure for OpenAI-compatible APIs.
// 参数增加规范：无引用的参数必须使用json.RawMessage类型，并添加omitempty标签
type GeneralOpenAIRequest struct {
	Model               string            `json:"model,omitempty"`
	Messages            []Message         `json:"messages,omitempty"`
	Prompt              any               `json:"prompt,omitempty"`
	Prefix              any               `json:"prefix,omitempty"`
	Suffix              any               `json:"suffix,omitempty"`
	Stream              *bool             `json:"stream,omitempty"`
	StreamOptions       *StreamOptions    `json:"stream_options,omitempty"`
	MaxTokens           *uint             `json:"max_tokens,omitempty"`
	MaxCompletionTokens *uint             `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	IncludeReasoning    *bool             `json:"include_reasoning,omitempty"`
	Verbosity           json.RawMessage   `json:"verbosity,omitempty"` // gpt-5
	Temperature         *float64          `json:"temperature,omitempty"`
	TopP                *float64          `json:"top_p,omitempty"`
	TopK                *int              `json:"top_k,omitempty"`
	Stop                any               `json:"stop,omitempty"`
	N                   *int              `json:"n,omitempty"`
	Input               any               `json:"input,omitempty"`
	Instruction         string            `json:"instruction,omitempty"`
	Size                string            `json:"size,omitempty"`
	Functions           json.RawMessage   `json:"functions,omitempty"`
	FrequencyPenalty    *float64          `json:"frequency_penalty,omitempty"`
	PresencePenalty     *float64          `json:"presence_penalty,omitempty"`
	ResponseFormat      *ResponseFormat   `json:"response_format,omitempty"`
	EncodingFormat      json.RawMessage   `json:"encoding_format,omitempty"`
	Seed                *float64          `json:"seed,omitempty"`
	ParallelTooCalls    *bool             `json:"parallel_tool_calls,omitempty"`
	Tools               []ToolCallRequest `json:"tools,omitempty"`
	ToolChoice          any               `json:"tool_choice,omitempty"`
	FunctionCall        json.RawMessage   `json:"function_call,omitempty"`
	User                json.RawMessage   `json:"user,omitempty"`
	// ServiceTier specifies upstream service level and may affect billing.
	// This field is filtered by default and can be enabled via channel setting allow_service_tier.
	ServiceTier json.RawMessage `json:"service_tier,omitempty"`
	LogProbs    *bool           `json:"logprobs,omitempty"`
	TopLogProbs *int            `json:"top_logprobs,omitempty"`
	Dimensions  *int            `json:"dimensions,omitempty"`
	Modalities  json.RawMessage `json:"modalities,omitempty"`
	Audio       json.RawMessage `json:"audio,omitempty"`
	// 安全标识符，用于帮助 OpenAI 检测可能违反使用政策的应用程序用户
	// 注意：此字段会向 OpenAI 发送用户标识信息，默认过滤，可通过 allow_safety_identifier 开启
	SafetyIdentifier json.RawMessage `json:"safety_identifier,omitempty"`
	// Whether or not to store the output of this chat completion request for use in our model distillation or evals products.
	// 是否存储此次请求数据供 OpenAI 用于评估和优化产品
	// 注意：默认允许透传，可通过 disable_store 禁用；禁用后可能导致 Codex 无法正常使用
	Store json.RawMessage `json:"store,omitempty"`
	// Used by OpenAI to cache responses for similar requests to optimize your cache hit rates. Replaces the user field
	PromptCacheKey       string          `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention json.RawMessage `json:"prompt_cache_retention,omitempty"`
	LogitBias            json.RawMessage `json:"logit_bias,omitempty"`
	Metadata             json.RawMessage `json:"metadata,omitempty"`
	Prediction           json.RawMessage `json:"prediction,omitempty"`
	// gemini
	ExtraBody json.RawMessage `json:"extra_body,omitempty"`
	//xai
	SearchParameters json.RawMessage `json:"search_parameters,omitempty"`
	// claude
	WebSearchOptions *WebSearchOptions `json:"web_search_options,omitempty"`
	// OpenRouter Params
	Usage     json.RawMessage `json:"usage,omitempty"`
	Reasoning json.RawMessage `json:"reasoning,omitempty"`
	// Ali Qwen Params
	VlHighResolutionImages json.RawMessage `json:"vl_high_resolution_images,omitempty"`
	EnableThinking         json.RawMessage `json:"enable_thinking,omitempty"`
	ChatTemplateKwargs     json.RawMessage `json:"chat_template_kwargs,omitempty"`
	EnableSearch           json.RawMessage `json:"enable_search,omitempty"`
	// ollama Params
	Think json.RawMessage `json:"think,omitempty"`
	// baidu v2
	WebSearch json.RawMessage `json:"web_search,omitempty"`
	// doubao,zhipu_v4
	THINKING json.RawMessage `json:"thinking,omitempty"`
	// pplx Params
	SearchDomainFilter     json.RawMessage `json:"search_domain_filter,omitempty"`
	SearchRecencyFilter    json.RawMessage `json:"search_recency_filter,omitempty"`
	ReturnImages           *bool           `json:"return_images,omitempty"`
	ReturnRelatedQuestions *bool           `json:"return_related_questions,omitempty"`
	SearchMode             json.RawMessage `json:"search_mode,omitempty"`
	// Minimax
	ReasoningSplit json.RawMessage `json:"reasoning_split,omitempty"`
}

func (r *GeneralOpenAIRequest) GetTokenCountMeta() *types.TokenCountMeta {
	var tokenCountMeta types.TokenCountMeta
	var texts = make([]string, 0)
	var fileMeta = make([]*types.FileMeta, 0)

	if r.Prompt != nil {
		switch v := r.Prompt.(type) {
		case string:
			texts = append(texts, v)
		case []any:
			for _, item := range v {
				if str, ok := item.(string); ok {
					texts = append(texts, str)
				}
			}
		default:
			texts = append(texts, fmt.Sprintf("%v", r.Prompt))
		}
	}

	if r.Input != nil {
		inputs := r.ParseInput()
		texts = append(texts, inputs...)
	}

	maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
	maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
	if maxCompletionTokens > maxTokens {
		tokenCountMeta.MaxTokens = int(maxCompletionTokens)
	} else {
		tokenCountMeta.MaxTokens = int(maxTokens)
	}

	for _, message := range r.Messages {
		tokenCountMeta.MessagesCount++
		texts = append(texts, message.Role)
		if message.Content != nil {
			if message.Name != nil {
				tokenCountMeta.NameCount++
				texts = append(texts, *message.Name)
			}
			arrayContent := message.ParseContent()
			for _, m := range arrayContent {
				if meta := m.ToFileMeta(); meta != nil {
					fileMeta = append(fileMeta, meta)
				} else if m.Type == ContentTypeText {
					texts = append(texts, m.Text)
				}
			}
		}
	}

	if r.Tools != nil {
		openaiTools := r.Tools
		for _, tool := range openaiTools {
			tokenCountMeta.ToolsCount++
			texts = append(texts, tool.Function.Name)
			if tool.Function.Description != "" {
				texts = append(texts, tool.Function.Description)
			}
			if tool.Function.Parameters != nil {
				texts = append(texts, fmt.Sprintf("%v", tool.Function.Parameters))
			}
		}
		//toolTokens := CountTokenInput(countStr, request.Model)
		//tkm += 8
		//tkm += toolTokens
	}
	tokenCountMeta.CombineText = strings.Join(texts, "\n")
	tokenCountMeta.Files = fileMeta
	return &tokenCountMeta
}

func (r *GeneralOpenAIRequest) IsStream(c *gin.Context) bool {
	return lo.FromPtrOr(r.Stream, false)
}

func (r *GeneralOpenAIRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}

func (r *GeneralOpenAIRequest) SetServiceTier(tier string) {
	r.ServiceTier = nil
	if tier != "" {
		r.ServiceTier, _ = common.Marshal(tier)
	}
}

func (r *GeneralOpenAIRequest) ToMap() map[string]any {
	result := make(map[string]any)
	data, _ := common.Marshal(r)
	_ = common.Unmarshal(data, &result)
	return result
}

func IsOpenAIReasoningOModel(modelName string) bool {
	return strings.HasPrefix(modelName, "o1") ||
		strings.HasPrefix(modelName, "o3") ||
		strings.HasPrefix(modelName, "o4")
}

func IsOpenAIGPT5Model(modelName string) bool {
	return strings.HasPrefix(modelName, "gpt-5")
}

func (r *GeneralOpenAIRequest) GetSystemRoleName() string {
	if IsOpenAIReasoningOModel(r.Model) {
		if !strings.HasPrefix(r.Model, "o1-mini") && !strings.HasPrefix(r.Model, "o1-preview") {
			return "developer"
		}
	} else if IsOpenAIGPT5Model(r.Model) {
		return "developer"
	}
	return "system"
}

const CustomType = "custom"

type ToolCallRequest struct {
	ID           string          `json:"id,omitempty"`
	Type         string          `json:"type"`
	Function     FunctionRequest `json:"function,omitempty"`
	Strict       *bool           `json:"strict,omitempty"`
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
	Custom       json.RawMessage `json:"custom,omitempty"`
	// ExtraContent carries provider extensions such as Gemini's google.thought_signature.
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

type FunctionRequest struct {
	Description  string          `json:"description,omitempty"`
	Name         string          `json:"name"`
	Parameters   any             `json:"parameters,omitempty"`
	Arguments    string          `json:"arguments,omitempty"`
	Strict       *bool           `json:"strict,omitempty"`
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
}

type StreamOptions struct {
	IncludeUsage bool `json:"include_usage,omitempty"`
	// IncludeObfuscation is only for /v1/responses stream payload.
	// This field is filtered by default and can be enabled via channel setting allow_include_obfuscation.
	IncludeObfuscation bool `json:"include_obfuscation,omitempty"`
}

func (r *GeneralOpenAIRequest) GetMaxTokens() uint {
	maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
	if maxCompletionTokens != 0 {
		return maxCompletionTokens
	}
	return lo.FromPtrOr(r.MaxTokens, uint(0))
}

func (r *GeneralOpenAIRequest) ParseInput() []string {
	if r.Input == nil {
		return nil
	}
	var input []string
	switch r.Input.(type) {
	case string:
		input = []string{r.Input.(string)}
	case []any:
		input = make([]string, 0, len(r.Input.([]any)))
		for _, item := range r.Input.([]any) {
			if str, ok := item.(string); ok {
				input = append(input, str)
			}
		}
	}
	return input
}

type Message struct {
	Role             string           `json:"role"`
	Content          any              `json:"content"`
	Audio            json.RawMessage  `json:"audio,omitempty"`
	Name             *string          `json:"name,omitempty"`
	Prefix           *bool            `json:"prefix,omitempty"`
	ReasoningContent *string          `json:"reasoning_content,omitempty"`
	Reasoning        *string          `json:"reasoning,omitempty"`
	ToolCalls        json.RawMessage  `json:"tool_calls,omitempty"`
	ToolCallId       string           `json:"tool_call_id,omitempty"`
	CacheControl     json.RawMessage  `json:"cache_control,omitempty"`
	Annotations      []ChatAnnotation `json:"annotations,omitempty"`
	// ExtraContent carries provider extensions such as Gemini's google.thought_signature.
	ExtraContent  json.RawMessage `json:"extra_content,omitempty"`
	parsedContent []MediaContent
	//parsedStringContent *string
}

type MediaContent struct {
	Type       string `json:"type"`
	Text       string `json:"text,omitempty"`
	ImageUrl   any    `json:"image_url,omitempty"`
	InputAudio any    `json:"input_audio,omitempty"`
	File       any    `json:"file,omitempty"`
	VideoUrl   any    `json:"video_url,omitempty"`
	// NOTE: This source can represent data that does not fit the Chat wire format.
	FileSource types.FileSource `json:"-"`
	// OpenRouter Params
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
}

// NOTE: Stringifying media fields can turn invalid values into apparent file data.
func mediaString(value any) string {
	s, _ := value.(string)
	return s
}

func mediaURL(value any) string {
	if obj, ok := value.(map[string]any); ok {
		return mediaString(obj["url"])
	}
	return mediaString(value)
}

func mediaFilename(file map[string]any) string {
	if name := mediaString(file["filename"]); name != "" {
		return name
	}
	return mediaString(file["file_name"])
}

func (m *MediaContent) GetImageMedia() *MessageImageUrl {
	switch image := m.ImageUrl.(type) {
	case *MessageImageUrl:
		return image
	case MessageImageUrl:
		return &image
	case string:
		return &MessageImageUrl{Url: image}
	case map[string]any:
		return &MessageImageUrl{
			Url:      mediaString(image["url"]),
			Detail:   mediaString(image["detail"]),
			MimeType: mediaString(image["mime_type"]),
		}
	}
	return nil
}

func (m *MediaContent) GetInputAudio() *MessageInputAudio {
	switch audio := m.InputAudio.(type) {
	case *MessageInputAudio:
		return audio
	case MessageInputAudio:
		return &audio
	case map[string]any:
		return &MessageInputAudio{Data: mediaString(audio["data"]), Format: mediaString(audio["format"])}
	}
	return nil
}

func (m *MediaContent) GetFile() *MessageFile {
	switch file := m.File.(type) {
	case *MessageFile:
		return file
	case MessageFile:
		return &file
	case map[string]any:
		return &MessageFile{
			FileName: mediaFilename(file),
			FileData: mediaString(file["file_data"]),
			FileUrl:  mediaURL(file["file_url"]),
			FileId:   mediaString(file["file_id"]),
		}
	}
	return nil
}

func (m *MediaContent) GetVideoUrl() *MessageVideoUrl {
	switch video := m.VideoUrl.(type) {
	case *MessageVideoUrl:
		return video
	case MessageVideoUrl:
		return &video
	case string, map[string]any:
		return &MessageVideoUrl{Url: mediaURL(video)}
	}
	return nil
}

func (m *MediaContent) ToFileSource() types.FileSource {
	if m.FileSource != nil {
		return m.FileSource
	}
	switch m.Type {
	case ContentTypeImageURL:
		img := m.GetImageMedia()
		if img == nil || img.Url == "" {
			return nil
		}
		return types.NewFileSourceFromData(img.Url, img.MimeType)
	case ContentTypeInputAudio:
		audio := m.GetInputAudio()
		if audio == nil || !isInlineAudio(audio.Data) {
			return nil
		}
		mimeType := ""
		if audio.Format != "" {
			mimeType = "audio/" + audio.Format
		}
		return types.NewBase64FileSource(audio.Data, mimeType)
	case ContentTypeFile:
		file := m.GetFile()
		if file == nil || file.FileId != "" {
			return nil
		}
		if file.FileData != "" {
			return types.NewFileSourceFromData(file.FileData, "")
		}
		if file.FileUrl != "" {
			return types.NewFileSourceFromData(file.FileUrl, "")
		}
	case ContentTypeVideoUrl:
		video := m.GetVideoUrl()
		if video == nil || video.Url == "" {
			return nil
		}
		return types.NewFileSourceFromData(video.Url, "")
	}
	return nil
}

func (m *MediaContent) ToFileMeta() *types.FileMeta {
	source := m.ToFileSource()
	if source == nil {
		return nil
	}
	meta := &types.FileMeta{Source: source}
	switch m.Type {
	case ContentTypeImageURL:
		meta.FileType = types.FileTypeImage
		if img := m.GetImageMedia(); img != nil {
			meta.Detail = img.Detail
		}
	case ContentTypeInputAudio:
		meta.FileType = types.FileTypeAudio
	case ContentTypeFile:
		meta.FileType = types.FileTypeFile
	case ContentTypeVideoUrl:
		meta.FileType = types.FileTypeVideo
	}
	return meta
}

type MessageImageUrl struct {
	Url      string `json:"url"`
	Detail   string `json:"detail,omitempty"`
	MimeType string `json:"-"`
}

func (m *MessageImageUrl) IsRemoteImage() bool {
	return strings.HasPrefix(m.Url, "http")
}

// NOTE: Input audio never gives the gateway a remote URL to fetch.
func isInlineAudio(data string) bool {
	data = strings.TrimSpace(data)
	return data != "" && (!strings.Contains(data, ":") || strings.HasPrefix(data, "data:"))
}

type MessageInputAudio struct {
	Data   string `json:"data"` //base64
	Format string `json:"format"`
}

type MessageFile struct {
	FileName string `json:"filename,omitempty"`
	FileData string `json:"file_data,omitempty"`
	FileUrl  string `json:"file_url,omitempty"`
	FileId   string `json:"file_id,omitempty"`
}

type MessageVideoUrl struct {
	Url string `json:"url"`
}

const (
	ContentTypeText       = "text"
	ContentTypeImageURL   = "image_url"
	ContentTypeInputAudio = "input_audio"
	ContentTypeFile       = "file"
	ContentTypeVideoUrl   = "video_url" // 阿里百炼视频识别
	//ContentTypeAudioUrl   = "audio_url"
)

func (m *Message) GetReasoningContent() string {
	if m.ReasoningContent == nil && m.Reasoning == nil {
		return ""
	}
	if m.ReasoningContent != nil {
		return *m.ReasoningContent
	}
	return *m.Reasoning
}

func (m *Message) GetPrefix() bool {
	if m.Prefix == nil {
		return false
	}
	return *m.Prefix
}

func (m *Message) SetPrefix(prefix bool) {
	m.Prefix = &prefix
}

func (m *Message) ParseToolCalls() []ToolCallRequest {
	if m.ToolCalls == nil {
		return nil
	}
	var toolCalls []ToolCallRequest
	if err := json.Unmarshal(m.ToolCalls, &toolCalls); err == nil {
		return toolCalls
	}
	return toolCalls
}

func (m *Message) SetToolCalls(toolCalls any) {
	toolCallsJson, _ := json.Marshal(toolCalls)
	m.ToolCalls = toolCallsJson
}

func (m *Message) StringContent() string {
	switch m.Content.(type) {
	case string:
		return m.Content.(string)
	case []any:
		var contentStr string
		for _, contentItem := range m.Content.([]any) {
			contentMap, ok := contentItem.(map[string]any)
			if !ok {
				continue
			}
			if contentMap["type"] == ContentTypeText {
				if subStr, ok := contentMap["text"].(string); ok {
					contentStr += subStr
				}
			}
		}
		return contentStr
	}

	return ""
}

func (m *Message) SetNullContent() {
	m.Content = nil
	m.parsedContent = nil
}

func (m *Message) SetStringContent(content string) {
	m.Content = content
	m.parsedContent = nil
}

func (m *Message) SetMediaContent(content []MediaContent) {
	m.Content = content
	m.parsedContent = content
}

func (m *Message) IsStringContent() bool {
	_, ok := m.Content.(string)
	if ok {
		return true
	}
	return false
}

func (m *Message) ParseContent() []MediaContent {
	if m.Content == nil {
		return nil
	}
	if len(m.parsedContent) == 0 {
		m.parsedContent, _ = m.parseContent(false)
	}
	return m.parsedContent
}

// NOTE: The permissive cache may omit malformed parts and their original indices.
func (m *Message) ParseContentForConversion() ([]MediaContent, error) {
	return m.parseContent(true)
}

func (m *Message) parseContent(strict bool) ([]MediaContent, error) {
	switch content := m.Content.(type) {
	case string:
		return []MediaContent{{Type: ContentTypeText, Text: content}}, nil
	case []MediaContent:
		if strict {
			for i := range content {
				if err := content[i].validateMedia(true); err != nil {
					return nil, fmt.Errorf("content[%d]: %w", i, err)
				}
			}
		}
		return content, nil
	case []any:
		var parts []MediaContent
		for i, raw := range content {
			var part MediaContent
			switch item := raw.(type) {
			case MediaContent:
				part = item
			case string:
				if m.Role != "tool" {
					continue
				}
				part = MediaContent{Type: ContentTypeText, Text: item}
			case map[string]any:
				part = parseChatPart(item)
				if part.Type == "" {
					continue
				}
			default:
				continue
			}
			if err := part.validateMedia(strict); err != nil {
				if strict {
					return nil, fmt.Errorf("content[%d]: %w", i, err)
				}
				continue
			}
			parts = append(parts, part)
		}
		return parts, nil
	}
	return nil, nil
}

func parseChatPart(item map[string]any) MediaContent {
	raw := MediaContent{
		ImageUrl:   item["image_url"],
		InputAudio: item["input_audio"],
		File:       item["file"],
		VideoUrl:   item["video_url"],
	}
	part := MediaContent{Type: mediaString(item["type"])}
	switch part.Type {
	case ContentTypeText:
		text, ok := item["text"].(string)
		if !ok {
			return MediaContent{}
		}
		part.Text = text
	case ContentTypeImageURL:
		image := raw.GetImageMedia()
		if detail := mediaString(item["detail"]); image != nil && image.Detail == "" && detail != "" {
			image = &MessageImageUrl{Url: image.Url, MimeType: image.MimeType, Detail: detail}
		}
		part.ImageUrl = image
	case ContentTypeInputAudio:
		part.InputAudio = raw.GetInputAudio()
	case ContentTypeFile:
		part.File = raw.GetFile()
	case ContentTypeVideoUrl:
		part.VideoUrl = raw.GetVideoUrl()
	default:
		return MediaContent{}
	}
	if cache, ok := item["cache_control"].(map[string]any); ok {
		part.CacheControl, _ = common.Marshal(cache)
	}
	return part
}

func hasOneMediaSource(sources ...string) bool {
	count := 0
	for _, source := range sources {
		if source == "" {
			continue
		}
		if strings.TrimSpace(source) == "" {
			return false
		}
		count++
	}
	return count == 1
}

func (m *MediaContent) validateMedia(strict bool) error {
	if m.FileSource != nil {
		return nil
	}
	switch m.Type {
	case ContentTypeImageURL:
		if image := m.GetImageMedia(); image == nil || strings.TrimSpace(image.Url) == "" {
			return fmt.Errorf("%w: image_url requires a URL", types.ErrUnsupportedMedia)
		}
	case ContentTypeInputAudio:
		audio := m.GetInputAudio()
		if audio == nil || strings.TrimSpace(audio.Data) == "" || strings.TrimSpace(audio.Format) == "" {
			return fmt.Errorf("%w: input_audio requires data and format", types.ErrUnsupportedMedia)
		}
		if strict && !isInlineAudio(audio.Data) {
			return fmt.Errorf("%w: input_audio requires inline data", types.ErrUnsupportedMedia)
		}
	case ContentTypeFile:
		file := m.GetFile()
		if file == nil || (file.FileData == "" && file.FileUrl == "" && file.FileId == "") {
			return fmt.Errorf("%w: file requires a source", types.ErrUnsupportedMedia)
		}
		if strict && !hasOneMediaSource(file.FileData, file.FileUrl, file.FileId) {
			return fmt.Errorf("%w: file requires exactly one of file_data, file_url or file_id", types.ErrUnsupportedMedia)
		}
	case ContentTypeVideoUrl:
		if video := m.GetVideoUrl(); video == nil || strings.TrimSpace(video.Url) == "" {
			return fmt.Errorf("%w: video_url requires a URL", types.ErrUnsupportedMedia)
		}
	}
	return nil
}

// old code
/*func (m *Message) StringContent() string {
	if m.parsedStringContent != nil {
		return *m.parsedStringContent
	}

	var stringContent string
	if err := json.Unmarshal(m.Content, &stringContent); err == nil {
		m.parsedStringContent = &stringContent
		return stringContent
	}

	contentStr := new(strings.Builder)
	arrayContent := m.ParseContent()
	for _, content := range arrayContent {
		if content.Type == ContentTypeText {
			contentStr.WriteString(content.Text)
		}
	}
	stringContent = contentStr.String()
	m.parsedStringContent = &stringContent

	return stringContent
}

func (m *Message) SetNullContent() {
	m.Content = nil
	m.parsedStringContent = nil
	m.parsedContent = nil
}

func (m *Message) SetStringContent(content string) {
	jsonContent, _ := json.Marshal(content)
	m.Content = jsonContent
	m.parsedStringContent = &content
	m.parsedContent = nil
}

func (m *Message) SetMediaContent(content []MediaContent) {
	jsonContent, _ := json.Marshal(content)
	m.Content = jsonContent
	m.parsedContent = nil
	m.parsedStringContent = nil
}

func (m *Message) IsStringContent() bool {
	if m.parsedStringContent != nil {
		return true
	}
	var stringContent string
	if err := json.Unmarshal(m.Content, &stringContent); err == nil {
		m.parsedStringContent = &stringContent
		return true
	}
	return false
}

func (m *Message) ParseContent() []MediaContent {
	if m.parsedContent != nil {
		return m.parsedContent
	}

	var contentList []MediaContent

	// 先尝试解析为字符串
	var stringContent string
	if err := json.Unmarshal(m.Content, &stringContent); err == nil {
		contentList = []MediaContent{{
			Type: ContentTypeText,
			Text: stringContent,
		}}
		m.parsedContent = contentList
		return contentList
	}

	// 尝试解析为数组
	var arrayContent []map[string]interface{}
	if err := json.Unmarshal(m.Content, &arrayContent); err == nil {
		for _, contentItem := range arrayContent {
			contentType, ok := contentItem["type"].(string)
			if !ok {
				continue
			}

			switch contentType {
			case ContentTypeText:
				if text, ok := contentItem["text"].(string); ok {
					contentList = append(contentList, MediaContent{
						Type: ContentTypeText,
						Text: text,
					})
				}

			case ContentTypeImageURL:
				imageUrl := contentItem["image_url"]
				temp := &MessageImageUrl{
					Detail: "high",
				}
				switch v := imageUrl.(type) {
				case string:
					temp.Url = v
				case map[string]interface{}:
					url, ok1 := v["url"].(string)
					detail, ok2 := v["detail"].(string)
					if ok2 {
						temp.Detail = detail
					}
					if ok1 {
						temp.Url = url
					}
				}
				contentList = append(contentList, MediaContent{
					Type:     ContentTypeImageURL,
					ImageUrl: temp,
				})

			case ContentTypeInputAudio:
				if audioData, ok := contentItem["input_audio"].(map[string]interface{}); ok {
					data, ok1 := audioData["data"].(string)
					format, ok2 := audioData["format"].(string)
					if ok1 && ok2 {
						temp := &MessageInputAudio{
							Data:   data,
							Format: format,
						}
						contentList = append(contentList, MediaContent{
							Type:       ContentTypeInputAudio,
							InputAudio: temp,
						})
					}
				}
			case ContentTypeFile:
				if fileData, ok := contentItem["file"].(map[string]interface{}); ok {
					fileId, ok3 := fileData["file_id"].(string)
					if ok3 {
						contentList = append(contentList, MediaContent{
							Type: ContentTypeFile,
							File: &MessageFile{
								FileId: fileId,
							},
						})
					} else {
						fileName, ok1 := fileData["filename"].(string)
						fileDataStr, ok2 := fileData["file_data"].(string)
						if ok1 && ok2 {
							contentList = append(contentList, MediaContent{
								Type: ContentTypeFile,
								File: &MessageFile{
									FileName: fileName,
									FileData: fileDataStr,
								},
							})
						}
					}
				}
			case ContentTypeVideoUrl:
				if videoUrl, ok := contentItem["video_url"].(string); ok {
					contentList = append(contentList, MediaContent{
						Type: ContentTypeVideoUrl,
						VideoUrl: &MessageVideoUrl{
							Url: videoUrl,
						},
					})
				}
			}
		}
	}

	if len(contentList) > 0 {
		m.parsedContent = contentList
	}
	return contentList
}*/

type WebSearchOptions struct {
	SearchContextSize string          `json:"search_context_size,omitempty"`
	UserLocation      json.RawMessage `json:"user_location,omitempty"`
}

// https://platform.openai.com/docs/api-reference/responses/create
type OpenAIResponsesRequest struct {
	Model   string          `json:"model"`
	Input   json.RawMessage `json:"input,omitempty"`
	Include json.RawMessage `json:"include,omitempty"`
	// 在后台运行推理，暂时还不支持依赖的接口
	// Background         json.RawMessage `json:"background,omitempty"`
	Conversation       json.RawMessage `json:"conversation,omitempty"`
	ContextManagement  json.RawMessage `json:"context_management,omitempty"`
	Instructions       json.RawMessage `json:"instructions,omitempty"`
	MaxOutputTokens    *uint           `json:"max_output_tokens,omitempty"`
	TopLogProbs        *int            `json:"top_logprobs,omitempty"`
	Metadata           json.RawMessage `json:"metadata,omitempty"`
	ParallelToolCalls  json.RawMessage `json:"parallel_tool_calls,omitempty"`
	PreviousResponseID string          `json:"previous_response_id,omitempty"`
	Reasoning          *Reasoning      `json:"reasoning,omitempty"`
	// ServiceTier specifies upstream service level and may affect billing.
	// This field is filtered by default and can be enabled via channel setting allow_service_tier.
	ServiceTier string `json:"service_tier,omitempty"`
	// Store controls whether upstream may store request/response data.
	// This field is allowed by default and can be disabled via channel setting disable_store.
	Store                json.RawMessage `json:"store,omitempty"`
	PromptCacheKey       json.RawMessage `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention json.RawMessage `json:"prompt_cache_retention,omitempty"`
	// SafetyIdentifier carries client identity for policy abuse detection.
	// This field is filtered by default and can be enabled via channel setting allow_safety_identifier.
	SafetyIdentifier json.RawMessage `json:"safety_identifier,omitempty"`
	Stream           *bool           `json:"stream,omitempty"`
	StreamOptions    *StreamOptions  `json:"stream_options,omitempty"`
	Temperature      *float64        `json:"temperature,omitempty"`
	Text             json.RawMessage `json:"text,omitempty"`
	ToolChoice       json.RawMessage `json:"tool_choice,omitempty"`
	Tools            json.RawMessage `json:"tools,omitempty"` // 需要处理的参数很少，MCP 参数太多不确定，所以用 map
	TopP             *float64        `json:"top_p,omitempty"`
	Truncation       json.RawMessage `json:"truncation,omitempty"`
	User             json.RawMessage `json:"user,omitempty"`
	MaxToolCalls     *uint           `json:"max_tool_calls,omitempty"`
	Prompt           json.RawMessage `json:"prompt,omitempty"`
	// qwen
	EnableThinking json.RawMessage `json:"enable_thinking,omitempty"`
	// perplexity
	Preset json.RawMessage `json:"preset,omitempty"`
}

func (r *OpenAIResponsesRequest) GetTokenCountMeta() *types.TokenCountMeta {
	var fileMeta = make([]*types.FileMeta, 0)
	var texts = make([]string, 0)

	if r.Input != nil {
		for _, input := range r.ParseInput() {
			if input.Type == "input_text" {
				texts = append(texts, input.Text)
			} else if meta := input.ToFileMeta(); meta != nil {
				fileMeta = append(fileMeta, meta)
			}
		}
	}

	if len(r.Instructions) > 0 {
		texts = append(texts, string(r.Instructions))
	}

	if len(r.Metadata) > 0 {
		texts = append(texts, string(r.Metadata))
	}

	if len(r.Text) > 0 {
		texts = append(texts, string(r.Text))
	}

	if len(r.ToolChoice) > 0 {
		texts = append(texts, string(r.ToolChoice))
	}

	if len(r.Prompt) > 0 {
		texts = append(texts, string(r.Prompt))
	}

	if len(r.Tools) > 0 {
		texts = append(texts, string(r.Tools))
	}

	return &types.TokenCountMeta{
		CombineText: strings.Join(texts, "\n"),
		Files:       fileMeta,
		MaxTokens:   int(lo.FromPtrOr(r.MaxOutputTokens, uint(0))),
	}
}

func (r *OpenAIResponsesRequest) IsStream(c *gin.Context) bool {
	return lo.FromPtrOr(r.Stream, false)
}

func (r *OpenAIResponsesRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}

func (r *OpenAIResponsesRequest) GetToolsMap() []map[string]any {
	var toolsMap []map[string]any
	if len(r.Tools) > 0 {
		_ = common.Unmarshal(r.Tools, &toolsMap)
	}
	return toolsMap
}

type Reasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type Input struct {
	Type    string          `json:"type,omitempty"`
	Role    string          `json:"role,omitempty"`
	Content json.RawMessage `json:"content,omitempty"`
}

type MediaInput struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	FileUrl  string `json:"file_url,omitempty"`
	FileData string `json:"file_data,omitempty"`
	FileId   string `json:"file_id,omitempty"`
	FileName string `json:"filename,omitempty"`
	ImageUrl string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
	VideoId  string `json:"video_id,omitempty"`
	AudioUrl string `json:"audio_url,omitempty"`
	// NOTE: PCM settings and the legacy nested audio source are distinct fields.
	AudioFormat json.RawMessage    `json:"format,omitempty"`
	InputAudio  *MessageInputAudio `json:"input_audio,omitempty"`
}

// NOTE: Destination-specific format checks belong to converters, not this media view.
func ParseMediaInput(part map[string]any) (MediaInput, error) {
	input := MediaInput{Type: mediaString(part["type"]), FileId: mediaString(part["file_id"])}
	switch input.Type {
	case "input_text":
		input.Text = mediaString(part["text"])
	case "input_image":
		input.ImageUrl = mediaURL(part["image_url"])
		input.Detail = mediaString(part["detail"])
		if image, ok := part["image_url"].(map[string]any); ok && input.Detail == "" {
			input.Detail = mediaString(image["detail"])
		}
		if !hasOneMediaSource(input.ImageUrl, input.FileId) {
			return MediaInput{}, fmt.Errorf("%w: input_image requires exactly one of image_url or file_id", types.ErrUnsupportedMedia)
		}
	case "input_file":
		input.FileName = mediaFilename(part)
		input.FileData = mediaString(part["file_data"])
		input.FileUrl = mediaURL(part["file_url"])
		input.Detail = mediaString(part["detail"])
		if !hasOneMediaSource(input.FileData, input.FileUrl, input.FileId) {
			return MediaInput{}, fmt.Errorf("%w: input_file requires exactly one of file_data, file_url or file_id", types.ErrUnsupportedMedia)
		}
	case "input_audio":
		input.AudioUrl = mediaURL(part["audio_url"])
		if format := part["format"]; format != nil {
			var err error
			input.AudioFormat, err = common.Marshal(format)
			if err != nil {
				return MediaInput{}, fmt.Errorf("%w: invalid input_audio format", types.ErrUnsupportedMedia)
			}
		}
		if nested := part["input_audio"]; nested != nil {
			chat := MediaContent{Type: ContentTypeInputAudio, InputAudio: nested}
			if err := chat.validateMedia(true); err != nil {
				return MediaInput{}, err
			}
			input.InputAudio = chat.GetInputAudio()
			if input.AudioUrl != "" || input.FileId != "" {
				return MediaInput{}, fmt.Errorf("%w: conflicting input_audio sources", types.ErrUnsupportedMedia)
			}
		} else if !hasOneMediaSource(input.AudioUrl, input.FileId) {
			return MediaInput{}, fmt.Errorf("%w: input_audio requires exactly one of audio_url or file_id", types.ErrUnsupportedMedia)
		}
	case "input_video_reference":
		input.VideoId = mediaString(part["video_id"])
		if !hasOneMediaSource(input.VideoId, input.FileId) {
			return MediaInput{}, fmt.Errorf("%w: input_video_reference requires a single storage reference", types.ErrUnsupportedMedia)
		}
	default:
		return MediaInput{}, fmt.Errorf("%w: unsupported Responses content part", types.ErrUnsupportedMedia)
	}
	return input, nil
}

// NOTE: Provider IDs and remote audio do not become file sources.
func (input MediaInput) ToFileMeta() *types.FileMeta {
	if input.FileId != "" || input.VideoId != "" {
		return nil
	}
	var source types.FileSource
	var fileType types.FileType
	switch input.Type {
	case "input_image":
		fileType = types.FileTypeImage
		if input.ImageUrl != "" {
			source = types.NewFileSourceFromData(input.ImageUrl, "")
		}
	case "input_file":
		fileType = types.FileTypeFile
		if input.FileData != "" {
			source = types.NewBase64FileSource(input.FileData, "")
		} else if input.FileUrl != "" {
			source = types.NewFileSourceFromData(input.FileUrl, "")
		}
	case "input_audio":
		fileType = types.FileTypeAudio
		if input.InputAudio != nil {
			chat := MediaContent{Type: ContentTypeInputAudio, InputAudio: input.InputAudio}
			source = chat.ToFileSource()
		} else if strings.HasPrefix(input.AudioUrl, "data:") {
			source = types.NewBase64FileSource(input.AudioUrl, "")
		}
	}
	if source == nil {
		return nil
	}
	return &types.FileMeta{FileType: fileType, Source: source, Detail: input.Detail}
}

// NOTE: Estimation is best-effort. Converters validate parts with their original indices.
func (r *OpenAIResponsesRequest) ParseInput() []MediaInput {
	var raw any
	if len(r.Input) == 0 || common.Unmarshal(r.Input, &raw) != nil {
		return nil
	}
	if text, ok := raw.(string); ok {
		return []MediaInput{{Type: "input_text", Text: text}}
	}

	var inputs []MediaInput
	appendPart := func(part map[string]any) {
		if input, err := ParseMediaInput(part); err == nil {
			inputs = append(inputs, input)
		}
	}
	items, _ := raw.([]any)
	for _, item := range items {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		switch content := message["content"].(type) {
		case string:
			inputs = append(inputs, MediaInput{Type: "input_text", Text: content})
		case []any:
			for _, value := range content {
				if part, ok := value.(map[string]any); ok {
					appendPart(part)
				}
			}
		default:
			appendPart(message)
		}
	}
	return inputs
}
