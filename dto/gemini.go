package dto

import (
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type GeminiChatRequest struct {
	Requests           []GeminiChatRequest        `json:"requests,omitempty"` // For batch requests
	Contents           []GeminiChatContent        `json:"contents"`
	SafetySettings     []GeminiChatSafetySettings `json:"safetySettings,omitempty"`
	GenerationConfig   GeminiChatGenerationConfig `json:"generationConfig,omitempty"`
	Tools              json.RawMessage            `json:"tools,omitempty"`
	ToolConfig         *ToolConfig                `json:"toolConfig,omitempty"`
	SystemInstructions *GeminiChatContent         `json:"systemInstruction,omitempty"`
	CachedContent      string                     `json:"cachedContent,omitempty"`
	// NOTE: Only raw passthrough forwards service_tier. Converting to Gemini must not add it.
	PassthroughServiceTier json.RawMessage `json:"-"`
}

// UnmarshalJSON allows GeminiChatRequest to accept both snake_case and camelCase fields.
func (r *GeminiChatRequest) UnmarshalJSON(data []byte) error {
	type Alias GeminiChatRequest
	var aux struct {
		Alias
		SystemInstructionSnake *GeminiChatContent          `json:"system_instruction,omitempty"`
		GenerationConfigSnake  *GeminiChatGenerationConfig `json:"generation_config,omitempty"`
		ServiceTier            json.RawMessage             `json:"service_tier"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*r = GeminiChatRequest(aux.Alias)
	r.PassthroughServiceTier = aux.ServiceTier

	if aux.SystemInstructionSnake != nil {
		r.SystemInstructions = aux.SystemInstructionSnake
	}
	if aux.GenerationConfigSnake != nil {
		r.GenerationConfig = *aux.GenerationConfigSnake
	}

	return nil
}

type ToolConfig struct {
	FunctionCallingConfig            *FunctionCallingConfig `json:"functionCallingConfig,omitempty"`
	RetrievalConfig                  *RetrievalConfig       `json:"retrievalConfig,omitempty"`
	IncludeServerSideToolInvocations *bool                  `json:"includeServerSideToolInvocations,omitempty"`
}

type FunctionCallingConfig struct {
	Mode                 FunctionCallingConfigMode `json:"mode,omitempty"`
	AllowedFunctionNames []string                  `json:"allowedFunctionNames,omitempty"`
}
type FunctionCallingConfigMode string

type RetrievalConfig struct {
	LatLng       *LatLng `json:"latLng,omitempty"`
	LanguageCode string  `json:"languageCode,omitempty"`
}

type LatLng struct {
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

func (r *GeminiChatRequest) GetTokenCountMeta() *types.TokenCountMeta {
	var files []*types.FileMeta = make([]*types.FileMeta, 0)

	var maxTokens int

	if r.GenerationConfig.MaxOutputTokens != nil && *r.GenerationConfig.MaxOutputTokens > 0 {
		maxTokens = int(*r.GenerationConfig.MaxOutputTokens)
	}

	var inputTexts []string
	for _, content := range r.Contents {
		texts, partFiles := geminiPartsTokenInputs(content.Parts)
		inputTexts = append(inputTexts, texts...)
		files = append(files, partFiles...)
	}

	inputText := strings.Join(inputTexts, "\n")
	return &types.TokenCountMeta{
		CombineText: inputText,
		Files:       files,
		MaxTokens:   maxTokens,
	}
}

func geminiPartsTokenInputs(parts []GeminiPart) (texts []string, files []*types.FileMeta) {
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
		source := part.InlineData.ToFileSource()
		if source == nil {
			continue
		}
		mimeType := part.InlineData.MimeType
		var fileType types.FileType
		if strings.HasPrefix(mimeType, "image/") {
			fileType = types.FileTypeImage
		} else if strings.HasPrefix(mimeType, "audio/") {
			fileType = types.FileTypeAudio
		} else if strings.HasPrefix(mimeType, "video/") {
			fileType = types.FileTypeVideo
		} else {
			fileType = types.FileTypeFile
		}
		files = append(files, &types.FileMeta{
			FileType: fileType,
			Source:   source,
		})
	}
	return texts, files
}

func (r *GeminiChatRequest) IsStream(c *gin.Context) bool {
	if c.Query("alt") == "sse" {
		return true
	}
	// Native Gemini API uses URL action to indicate streaming:
	// /v1beta/models/{model}:streamGenerateContent
	if strings.Contains(c.Request.URL.Path, "streamGenerateContent") {
		return true
	}
	return false
}

func (r *GeminiChatRequest) SetModelName(modelName string) {
	// GeminiChatRequest does not have a model field, so this method does nothing.
}

func (r *GeminiChatRequest) GetTools() []GeminiChatTool {
	var tools []GeminiChatTool
	if strings.HasPrefix(string(r.Tools), "[") {
		// is array
		if err := common.Unmarshal(r.Tools, &tools); err != nil {
			logger.LogError(nil, "error_unmarshalling_tools: "+err.Error())
			return nil
		}
	} else if strings.HasPrefix(string(r.Tools), "{") {
		// is object
		singleTool := GeminiChatTool{}
		if err := common.Unmarshal(r.Tools, &singleTool); err != nil {
			logger.LogError(nil, "error_unmarshalling_single_tool: "+err.Error())
			return nil
		}
		tools = []GeminiChatTool{singleTool}
	}
	return tools
}

func (r *GeminiChatRequest) SetTools(tools []GeminiChatTool) {
	if len(tools) == 0 {
		r.Tools = json.RawMessage("[]")
		return
	}

	// Marshal the tools to JSON
	data, err := common.Marshal(tools)
	if err != nil {
		logger.LogError(nil, "error_marshalling_tools: "+err.Error())
		return
	}
	r.Tools = data
}

type GeminiThinkingConfig struct {
	IncludeThoughts bool `json:"includeThoughts,omitempty"`
	ThinkingBudget  *int `json:"thinkingBudget,omitempty"`
	// TODO Conflict with thinkingbudget.
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
}

// UnmarshalJSON allows GeminiThinkingConfig to accept both snake_case and camelCase fields.
func (c *GeminiThinkingConfig) UnmarshalJSON(data []byte) error {
	type Alias GeminiThinkingConfig
	var aux struct {
		Alias
		IncludeThoughtsSnake *bool  `json:"include_thoughts,omitempty"`
		ThinkingBudgetSnake  *int   `json:"thinking_budget,omitempty"`
		ThinkingLevelSnake   string `json:"thinking_level,omitempty"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*c = GeminiThinkingConfig(aux.Alias)

	if aux.IncludeThoughtsSnake != nil {
		c.IncludeThoughts = *aux.IncludeThoughtsSnake
	}

	if aux.ThinkingBudgetSnake != nil {
		c.ThinkingBudget = aux.ThinkingBudgetSnake
	}

	if aux.ThinkingLevelSnake != "" {
		c.ThinkingLevel = aux.ThinkingLevelSnake
	}

	return nil
}

func (c *GeminiThinkingConfig) SetThinkingBudget(budget int) {
	c.ThinkingBudget = &budget
}

type GeminiInlineData struct {
	MimeType    string `json:"mimeType"`
	Data        string `json:"data"`
	DisplayName string `json:"displayName,omitempty"`
}

func (d *GeminiInlineData) ToFileSource() types.FileSource {
	if d == nil || d.Data == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(d.MimeType), "audio/") && !isInlineAudio(d.Data) {
		return nil
	}
	return types.NewFileSourceFromData(d.Data, d.MimeType)
}

func (g *GeminiInlineData) UnmarshalJSON(data []byte) error {
	type Alias GeminiInlineData // Use type alias to avoid recursion
	var aux struct {
		Alias
		MimeTypeSnake    string `json:"mime_type"`
		DisplayNameSnake string `json:"display_name"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*g = GeminiInlineData(aux.Alias)
	if aux.MimeTypeSnake != "" {
		g.MimeType = aux.MimeTypeSnake
	}
	if aux.DisplayNameSnake != "" {
		g.DisplayName = aux.DisplayNameSnake
	}
	return nil
}

type FunctionCall struct {
	FunctionName string `json:"name"`
	Arguments    any    `json:"args"`
}

type GeminiFunctionResponse struct {
	Name         string                 `json:"name"`
	Response     map[string]interface{} `json:"response"`
	WillContinue json.RawMessage        `json:"willContinue,omitempty"`
	Scheduling   json.RawMessage        `json:"scheduling,omitempty"`
	Parts        json.RawMessage        `json:"parts,omitempty"`
	ID           json.RawMessage        `json:"id,omitempty"`
}

type GeminiPartExecutableCode struct {
	Language string `json:"language,omitempty"`
	Code     string `json:"code,omitempty"`
}

type GeminiPartCodeExecutionResult struct {
	Outcome string `json:"outcome,omitempty"`
	Output  string `json:"output,omitempty"`
}

type GeminiFileData struct {
	MimeType    string `json:"mimeType,omitempty"`
	FileUri     string `json:"fileUri,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

// UnmarshalJSON custom unmarshaler for GeminiFileData to support snake_case and camelCase keys
func (f *GeminiFileData) UnmarshalJSON(data []byte) error {
	type Alias GeminiFileData
	var aux struct {
		Alias
		MimeTypeSnake    string `json:"mime_type"`
		DisplayNameSnake string `json:"display_name"`
		FileUriSnake     string `json:"file_uri"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*f = GeminiFileData(aux.Alias)
	if aux.MimeTypeSnake != "" {
		f.MimeType = aux.MimeTypeSnake
	}
	if aux.FileUriSnake != "" {
		f.FileUri = aux.FileUriSnake
	}
	if aux.DisplayNameSnake != "" {
		f.DisplayName = aux.DisplayNameSnake
	}
	return nil
}

type GeminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	InlineData       *GeminiInlineData       `json:"inlineData,omitempty"`
	FunctionCall     *FunctionCall           `json:"functionCall,omitempty"`
	ThoughtSignature json.RawMessage         `json:"thoughtSignature,omitempty"`
	FunctionResponse *GeminiFunctionResponse `json:"functionResponse,omitempty"`
	// NOTE: Part-level media resolution is an object, not the generation config enum.
	MediaProcessing     json.RawMessage                `json:"mediaProcessing,omitempty"`
	MediaResolution     json.RawMessage                `json:"mediaResolution,omitempty"`
	VideoMetadata       json.RawMessage                `json:"videoMetadata,omitempty"`
	AudioMetadata       json.RawMessage                `json:"audioMetadata,omitempty"`
	ImageMetadata       json.RawMessage                `json:"imageMetadata,omitempty"`
	DocumentMetadata    json.RawMessage                `json:"documentMetadata,omitempty"`
	SpreadsheetMetadata json.RawMessage                `json:"spreadsheetMetadata,omitempty"`
	AudioTranscription  json.RawMessage                `json:"audioTranscription,omitempty"`
	PartMetadata        json.RawMessage                `json:"partMetadata,omitempty"`
	FileData            *GeminiFileData                `json:"fileData,omitempty"`
	ExecutableCode      *GeminiPartExecutableCode      `json:"executableCode,omitempty"`
	CodeExecutionResult *GeminiPartCodeExecutionResult `json:"codeExecutionResult,omitempty"`
}

func (p *GeminiPart) UnmarshalJSON(data []byte) error {
	// Alias to avoid recursion during unmarshalling
	type Alias GeminiPart
	var aux struct {
		Alias
		InlineDataSnake          *GeminiInlineData       `json:"inline_data,omitempty"`
		FileDataSnake            *GeminiFileData         `json:"file_data,omitempty"`
		FunctionResponseSnake    *GeminiFunctionResponse `json:"function_response,omitempty"`
		MediaProcessingSnake     json.RawMessage         `json:"media_processing,omitempty"`
		MediaResolutionSnake     json.RawMessage         `json:"media_resolution,omitempty"`
		VideoMetadataSnake       json.RawMessage         `json:"video_metadata,omitempty"`
		AudioMetadataSnake       json.RawMessage         `json:"audio_metadata,omitempty"`
		ImageMetadataSnake       json.RawMessage         `json:"image_metadata,omitempty"`
		DocumentMetadataSnake    json.RawMessage         `json:"document_metadata,omitempty"`
		SpreadsheetMetadataSnake json.RawMessage         `json:"spreadsheet_metadata,omitempty"`
		AudioTranscriptionSnake  json.RawMessage         `json:"audio_transcription,omitempty"`
		PartMetadataSnake        json.RawMessage         `json:"part_metadata,omitempty"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*p = GeminiPart(aux.Alias)
	if aux.InlineDataSnake != nil {
		p.InlineData = aux.InlineDataSnake
	}
	if aux.FileDataSnake != nil {
		p.FileData = aux.FileDataSnake
	}
	if aux.FunctionResponseSnake != nil {
		p.FunctionResponse = aux.FunctionResponseSnake
	}
	if aux.MediaProcessingSnake != nil {
		p.MediaProcessing = aux.MediaProcessingSnake
	}
	if aux.MediaResolutionSnake != nil {
		p.MediaResolution = aux.MediaResolutionSnake
	}
	if aux.VideoMetadataSnake != nil {
		p.VideoMetadata = aux.VideoMetadataSnake
	}
	if aux.AudioMetadataSnake != nil {
		p.AudioMetadata = aux.AudioMetadataSnake
	}
	if aux.ImageMetadataSnake != nil {
		p.ImageMetadata = aux.ImageMetadataSnake
	}
	if aux.DocumentMetadataSnake != nil {
		p.DocumentMetadata = aux.DocumentMetadataSnake
	}
	if aux.SpreadsheetMetadataSnake != nil {
		p.SpreadsheetMetadata = aux.SpreadsheetMetadataSnake
	}
	if aux.AudioTranscriptionSnake != nil {
		p.AudioTranscription = aux.AudioTranscriptionSnake
	}
	if aux.PartMetadataSnake != nil {
		p.PartMetadata = aux.PartMetadataSnake
	}

	return nil
}

type GeminiChatContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []GeminiPart `json:"parts"`
}

type GeminiChatSafetySettings struct {
	Category  string `json:"category"`
	Threshold string `json:"threshold"`
}

type GeminiChatTool struct {
	GoogleSearch          any `json:"googleSearch,omitempty"`
	GoogleSearchRetrieval any `json:"googleSearchRetrieval,omitempty"`
	CodeExecution         any `json:"codeExecution,omitempty"`
	FunctionDeclarations  any `json:"functionDeclarations,omitempty"`
	URLContext            any `json:"urlContext,omitempty"`
}

type GeminiChatGenerationConfig struct {
	Temperature                *float64              `json:"temperature,omitempty"`
	TopP                       *float64              `json:"topP,omitempty"`
	TopK                       *float64              `json:"topK,omitempty"`
	MaxOutputTokens            *uint                 `json:"maxOutputTokens,omitempty"`
	CandidateCount             *int                  `json:"candidateCount,omitempty"`
	StopSequences              []string              `json:"stopSequences,omitempty"`
	ResponseMimeType           string                `json:"responseMimeType,omitempty"`
	ResponseFormat             json.RawMessage       `json:"responseFormat,omitempty"`
	ResponseSchema             any                   `json:"responseSchema,omitempty"`
	ResponseJsonSchema         json.RawMessage       `json:"responseJsonSchema,omitempty"`
	PresencePenalty            *float32              `json:"presencePenalty,omitempty"`
	FrequencyPenalty           *float32              `json:"frequencyPenalty,omitempty"`
	ResponseLogprobs           *bool                 `json:"responseLogprobs,omitempty"`
	Logprobs                   *int32                `json:"logprobs,omitempty"`
	EnableEnhancedCivicAnswers *bool                 `json:"enableEnhancedCivicAnswers,omitempty"`
	MediaResolution            MediaResolution       `json:"mediaResolution,omitempty"`
	Seed                       *int64                `json:"seed,omitempty"`
	ResponseModalities         []string              `json:"responseModalities,omitempty"`
	ThinkingConfig             *GeminiThinkingConfig `json:"thinkingConfig,omitempty"`
	SpeechConfig               json.RawMessage       `json:"speechConfig,omitempty"` // RawMessage to allow flexible speech config
	ImageConfig                json.RawMessage       `json:"imageConfig,omitempty"`  // RawMessage to allow flexible image config
}

// UnmarshalJSON allows GeminiChatGenerationConfig to accept both snake_case and camelCase fields.
func (c *GeminiChatGenerationConfig) UnmarshalJSON(data []byte) error {
	type Alias GeminiChatGenerationConfig
	var aux struct {
		Alias
		TopPSnake                       *float64              `json:"top_p,omitempty"`
		TopKSnake                       *float64              `json:"top_k,omitempty"`
		MaxOutputTokensSnake            *uint                 `json:"max_output_tokens,omitempty"`
		CandidateCountSnake             *int                  `json:"candidate_count,omitempty"`
		StopSequencesSnake              []string              `json:"stop_sequences,omitempty"`
		ResponseMimeTypeSnake           string                `json:"response_mime_type,omitempty"`
		ResponseFormatSnake             json.RawMessage       `json:"response_format,omitempty"`
		ResponseSchemaSnake             any                   `json:"response_schema,omitempty"`
		ResponseJsonSchemaSnake         json.RawMessage       `json:"response_json_schema,omitempty"`
		PresencePenaltySnake            *float32              `json:"presence_penalty,omitempty"`
		FrequencyPenaltySnake           *float32              `json:"frequency_penalty,omitempty"`
		ResponseLogprobsSnake           *bool                 `json:"response_logprobs,omitempty"`
		EnableEnhancedCivicAnswersSnake *bool                 `json:"enable_enhanced_civic_answers,omitempty"`
		MediaResolutionSnake            MediaResolution       `json:"media_resolution,omitempty"`
		ResponseModalitiesSnake         []string              `json:"response_modalities,omitempty"`
		ThinkingConfigSnake             *GeminiThinkingConfig `json:"thinking_config,omitempty"`
		SpeechConfigSnake               json.RawMessage       `json:"speech_config,omitempty"`
		ImageConfigSnake                json.RawMessage       `json:"image_config,omitempty"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*c = GeminiChatGenerationConfig(aux.Alias)

	// Prioritize snake_case if present
	if aux.TopPSnake != nil {
		c.TopP = aux.TopPSnake
	}
	if aux.TopKSnake != nil {
		c.TopK = aux.TopKSnake
	}
	if aux.MaxOutputTokensSnake != nil {
		c.MaxOutputTokens = aux.MaxOutputTokensSnake
	}
	if aux.CandidateCountSnake != nil {
		c.CandidateCount = aux.CandidateCountSnake
	}
	if len(aux.StopSequencesSnake) > 0 {
		c.StopSequences = aux.StopSequencesSnake
	}
	if aux.ResponseMimeTypeSnake != "" {
		c.ResponseMimeType = aux.ResponseMimeTypeSnake
	}
	if aux.ResponseFormatSnake != nil {
		c.ResponseFormat = aux.ResponseFormatSnake
	}
	if aux.ResponseSchemaSnake != nil {
		c.ResponseSchema = aux.ResponseSchemaSnake
	}
	if len(aux.ResponseJsonSchemaSnake) > 0 {
		c.ResponseJsonSchema = aux.ResponseJsonSchemaSnake
	}
	if aux.PresencePenaltySnake != nil {
		c.PresencePenalty = aux.PresencePenaltySnake
	}
	if aux.FrequencyPenaltySnake != nil {
		c.FrequencyPenalty = aux.FrequencyPenaltySnake
	}
	if aux.ResponseLogprobsSnake != nil {
		c.ResponseLogprobs = aux.ResponseLogprobsSnake
	}
	if aux.EnableEnhancedCivicAnswersSnake != nil {
		c.EnableEnhancedCivicAnswers = aux.EnableEnhancedCivicAnswersSnake
	}
	if aux.MediaResolutionSnake != "" {
		c.MediaResolution = aux.MediaResolutionSnake
	}
	if len(aux.ResponseModalitiesSnake) > 0 {
		c.ResponseModalities = aux.ResponseModalitiesSnake
	}
	if aux.ThinkingConfigSnake != nil {
		c.ThinkingConfig = aux.ThinkingConfigSnake
	}
	if len(aux.SpeechConfigSnake) > 0 {
		c.SpeechConfig = aux.SpeechConfigSnake
	}
	if len(aux.ImageConfigSnake) > 0 {
		c.ImageConfig = aux.ImageConfigSnake
	}

	return nil
}

type MediaResolution string

type GeminiGroundingWeb struct {
	URI   string `json:"uri,omitempty"`
	Title string `json:"title,omitempty"`
}

type GeminiGroundingChunk struct {
	Web *GeminiGroundingWeb `json:"web,omitempty"`
}

type GeminiGroundingSegment struct {
	PartIndex  *int   `json:"partIndex,omitempty"`
	StartIndex *int   `json:"startIndex,omitempty"`
	EndIndex   *int   `json:"endIndex,omitempty"`
	Text       string `json:"text,omitempty"`
}

type GeminiGroundingSupport struct {
	Segment               *GeminiGroundingSegment `json:"segment,omitempty"`
	GroundingChunkIndices []int                   `json:"groundingChunkIndices,omitempty"`
}

type GeminiGroundingMetadata struct {
	WebSearchQueries  []string                 `json:"webSearchQueries,omitempty"`
	GroundingChunks   []GeminiGroundingChunk   `json:"groundingChunks,omitempty"`
	GroundingSupports []GeminiGroundingSupport `json:"groundingSupports,omitempty"`
}

type GeminiUrlMetadata struct {
	RetrievedURL       string `json:"retrievedUrl,omitempty"`
	URLRetrievalStatus string `json:"urlRetrievalStatus,omitempty"`
}

type GeminiUrlContextMetadata struct {
	UrlMetadata []GeminiUrlMetadata `json:"urlMetadata,omitempty"`
}

type GeminiChatCandidate struct {
	Content            GeminiChatContent         `json:"content"`
	FinishReason       *string                   `json:"finishReason"`
	Index              int64                     `json:"index"`
	SafetyRatings      []GeminiChatSafetyRating  `json:"safetyRatings"`
	GroundingMetadata  *GeminiGroundingMetadata  `json:"groundingMetadata,omitempty"`
	UrlContextMetadata *GeminiUrlContextMetadata `json:"urlContextMetadata,omitempty"`
}

type GeminiChatSafetyRating struct {
	Category    string `json:"category"`
	Probability string `json:"probability"`
}

type GeminiChatPromptFeedback struct {
	SafetyRatings []GeminiChatSafetyRating `json:"safetyRatings"`
	BlockReason   *string                  `json:"blockReason,omitempty"`
}

type GeminiChatResponse struct {
	Candidates     []GeminiChatCandidate     `json:"candidates"`
	PromptFeedback *GeminiChatPromptFeedback `json:"promptFeedback,omitempty"`
	UsageMetadata  GeminiUsageMetadata       `json:"usageMetadata"`
}

type GeminiUsageMetadata struct {
	PromptTokenCount           int                         `json:"promptTokenCount"`
	ToolUsePromptTokenCount    int                         `json:"toolUsePromptTokenCount"`
	CandidatesTokenCount       int                         `json:"candidatesTokenCount"`
	TotalTokenCount            int                         `json:"totalTokenCount"`
	ThoughtsTokenCount         int                         `json:"thoughtsTokenCount"`
	CachedContentTokenCount    int                         `json:"cachedContentTokenCount"`
	PromptTokensDetails        []GeminiPromptTokensDetails `json:"promptTokensDetails"`
	ToolUsePromptTokensDetails []GeminiPromptTokensDetails `json:"toolUsePromptTokensDetails"`
	CandidatesTokensDetails    []GeminiPromptTokensDetails `json:"candidatesTokensDetails"`
}

type GeminiPromptTokensDetails struct {
	Modality   string `json:"modality"`
	TokenCount int    `json:"tokenCount"`
}

// Imagen related structs
type GeminiImageRequest struct {
	Instances  []GeminiImageInstance `json:"instances"`
	Parameters GeminiImageParameters `json:"parameters"`
}

type GeminiImageInstance struct {
	Prompt string `json:"prompt"`
}

type GeminiImageParameters struct {
	SampleCount      int    `json:"sampleCount,omitempty"`
	AspectRatio      string `json:"aspectRatio,omitempty"`
	PersonGeneration string `json:"personGeneration,omitempty"`
	ImageSize        string `json:"imageSize,omitempty"`
}

type GeminiImageResponse struct {
	Predictions []GeminiImagePrediction `json:"predictions"`
}

type GeminiImagePrediction struct {
	MimeType           string `json:"mimeType"`
	BytesBase64Encoded string `json:"bytesBase64Encoded"`
	RaiFilteredReason  string `json:"raiFilteredReason,omitempty"`
	SafetyAttributes   any    `json:"safetyAttributes,omitempty"`
}

// Embedding related structs
type GeminiEmbeddingRequest struct {
	Model                string            `json:"model,omitempty"`
	Content              GeminiChatContent `json:"content"`
	TaskType             string            `json:"taskType,omitempty"`
	Title                string            `json:"title,omitempty"`
	OutputDimensionality *int              `json:"outputDimensionality,omitempty"`
}

// UnmarshalJSON custom unmarshaler for GeminiEmbeddingRequest to support snake_case and camelCase keys
func (r *GeminiEmbeddingRequest) UnmarshalJSON(data []byte) error {
	type Alias GeminiEmbeddingRequest
	var aux struct {
		Alias
		TaskTypeSnake             string `json:"task_type"`
		OutputDimensionalitySnake *int   `json:"output_dimensionality"`
	}

	if err := common.Unmarshal(data, &aux); err != nil {
		return err
	}

	*r = GeminiEmbeddingRequest(aux.Alias)
	if aux.TaskTypeSnake != "" {
		r.TaskType = aux.TaskTypeSnake
	}
	if aux.OutputDimensionalitySnake != nil {
		r.OutputDimensionality = aux.OutputDimensionalitySnake
	}
	return nil
}

func (r *GeminiEmbeddingRequest) IsStream(c *gin.Context) bool {
	// Gemini embedding requests are not streamed
	return false
}

func (r *GeminiEmbeddingRequest) GetTokenCountMeta() *types.TokenCountMeta {
	texts, files := geminiPartsTokenInputs(r.Content.Parts)
	return &types.TokenCountMeta{
		CombineText: strings.Join(texts, "\n"),
		Files:       files,
	}
}

func (r *GeminiEmbeddingRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}

type GeminiBatchEmbeddingRequest struct {
	Requests []*GeminiEmbeddingRequest `json:"requests"`
}

func (r *GeminiBatchEmbeddingRequest) IsStream(c *gin.Context) bool {
	// Gemini batch embedding requests are not streamed
	return false
}

func (r *GeminiBatchEmbeddingRequest) GetTokenCountMeta() *types.TokenCountMeta {
	var inputTexts []string
	var files []*types.FileMeta
	for _, request := range r.Requests {
		meta := request.GetTokenCountMeta()
		if meta == nil {
			continue
		}
		if meta.CombineText != "" {
			inputTexts = append(inputTexts, meta.CombineText)
		}
		files = append(files, meta.Files...)
	}
	inputText := strings.Join(inputTexts, "\n")
	return &types.TokenCountMeta{
		CombineText: inputText,
		Files:       files,
	}
}

func (r *GeminiBatchEmbeddingRequest) SetModelName(modelName string) {
	if modelName != "" {
		for _, req := range r.Requests {
			req.SetModelName(modelName)
		}
	}
}

type GeminiEmbeddingResponse struct {
	Embedding     ContentEmbedding              `json:"embedding"`
	UsageMetadata *GeminiEmbeddingUsageMetadata `json:"usageMetadata,omitempty"`
}

type GeminiBatchEmbeddingResponse struct {
	Embeddings    []*ContentEmbedding           `json:"embeddings"`
	UsageMetadata *GeminiEmbeddingUsageMetadata `json:"usageMetadata,omitempty"`
}

type GeminiEmbeddingUsageMetadata struct {
	PromptTokenCount   int                         `json:"promptTokenCount"`
	PromptTokenDetails []GeminiPromptTokensDetails `json:"promptTokenDetails"`
	// NOTE: generateContent spells this key promptTokensDetails; accept both since the embedding docs use the singular form.
	PromptTokensDetails []GeminiPromptTokensDetails `json:"promptTokensDetails"`
}

func (m *GeminiEmbeddingUsageMetadata) ToUsageMetadata() GeminiUsageMetadata {
	return GeminiUsageMetadata{
		PromptTokenCount:    m.PromptTokenCount,
		TotalTokenCount:     m.PromptTokenCount,
		PromptTokensDetails: append(append([]GeminiPromptTokensDetails{}, m.PromptTokenDetails...), m.PromptTokensDetails...),
	}
}

type ContentEmbedding struct {
	Values []float64 `json:"values"`
}
