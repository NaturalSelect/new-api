package dto

import "github.com/QuantumNous/new-api/types"

const (
	RealtimeEventTypeError              = "error"
	RealtimeEventTypeSessionUpdate      = "session.update"
	RealtimeEventTypeConversationCreate = "conversation.item.create"
	RealtimeEventTypeResponseCreate     = "response.create"
	RealtimeEventInputAudioBufferAppend = "input_audio_buffer.append"
)

const (
	RealtimeEventTypeResponseCreated                = "response.created"
	RealtimeEventTypeResponseDone                   = "response.done"
	RealtimeEventTypeSessionUpdated                 = "session.updated"
	RealtimeEventTypeSessionCreated                 = "session.created"
	RealtimeEventResponseAudioDelta                 = "response.audio.delta"
	RealtimeEventResponseOutputAudioDelta           = "response.output_audio.delta"
	RealtimeEventResponseOutputAudioTranscriptDelta = "response.output_audio_transcript.delta"
	RealtimeEventResponseTextDelta                  = "response.text.delta"
	RealtimeEventResponseOutputTextDelta            = "response.output_text.delta"
	RealtimeEventResponseAudioTranscriptionDelta    = "response.audio_transcript.delta"
	RealtimeEventResponseFunctionCallArgumentsDelta = "response.function_call_arguments.delta"
	RealtimeEventResponseFunctionCallArgumentsDone  = "response.function_call_arguments.done"
	RealtimeEventConversationItemCreated            = "conversation.item.created"
)

type RealtimeEvent struct {
	EventId    string `json:"event_id"`
	ResponseID string `json:"response_id,omitempty"`
	Type       string `json:"type"`
	//PreviousItemId string `json:"previous_item_id"`
	ServiceTier string             `json:"service_tier,omitempty"`
	Session     *RealtimeSession   `json:"session,omitempty"`
	Item        *RealtimeItem      `json:"item,omitempty"`
	Error       *types.OpenAIError `json:"error,omitempty"`
	Response    *RealtimeResponse  `json:"response,omitempty"`
	Delta       string             `json:"delta,omitempty"`
	Audio       string             `json:"audio,omitempty"`
}

type RealtimeResponse struct {
	ID          string         `json:"id,omitempty"`
	ServiceTier string         `json:"service_tier,omitempty"`
	Usage       *RealtimeUsage `json:"usage"`
}

type RealtimeUsage struct {
	TotalTokens        int                `json:"total_tokens"`
	InputTokens        int                `json:"input_tokens"`
	OutputTokens       int                `json:"output_tokens"`
	InputTokenDetails  InputTokenDetails  `json:"input_token_details"`
	OutputTokenDetails OutputTokenDetails `json:"output_token_details"`
}

// NOTE: A total alone cannot be priced, and cache and reasoning tokens are subsets of other counts.
func (u *RealtimeUsage) BillableTokenCounts() (input, output int) {
	in, out := &u.InputTokenDetails, &u.OutputTokenDetails
	return max(u.InputTokens, in.TextTokens+in.AudioTokens+in.ImageTokens),
		max(u.OutputTokens, out.TextTokens+out.AudioTokens+out.ImageTokens)
}

func (u *RealtimeUsage) Add(v *RealtimeUsage) {
	u.TotalTokens += v.TotalTokens
	u.InputTokens += v.InputTokens
	u.OutputTokens += v.OutputTokens
	u.InputTokenDetails.TextTokens += v.InputTokenDetails.TextTokens
	u.InputTokenDetails.AudioTokens += v.InputTokenDetails.AudioTokens
	u.InputTokenDetails.CachedTokens += v.InputTokenDetails.CachedTokens
	if cached := v.InputTokenDetails.CachedTokensDetails; cached != nil {
		if u.InputTokenDetails.CachedTokensDetails == nil {
			u.InputTokenDetails.CachedTokensDetails = &CachedTokensDetails{}
		}
		u.InputTokenDetails.CachedTokensDetails.AudioTokens += cached.AudioTokens
		u.InputTokenDetails.CachedTokensDetails.TextTokens += cached.TextTokens
	}
	u.InputTokenDetails.CachedCreationTokens += v.InputTokenDetails.CachedCreationTokens
	u.InputTokenDetails.ImageTokens += v.InputTokenDetails.ImageTokens
	u.OutputTokenDetails.TextTokens += v.OutputTokenDetails.TextTokens
	u.OutputTokenDetails.AudioTokens += v.OutputTokenDetails.AudioTokens
	u.OutputTokenDetails.ImageTokens += v.OutputTokenDetails.ImageTokens
	u.OutputTokenDetails.ReasoningTokens += v.OutputTokenDetails.ReasoningTokens
}

type RealtimeSession struct {
	ServiceTier             string                  `json:"service_tier,omitempty"`
	Modalities              []string                `json:"modalities"`
	Instructions            string                  `json:"instructions"`
	Voice                   string                  `json:"voice"`
	InputAudioFormat        string                  `json:"input_audio_format"`
	OutputAudioFormat       string                  `json:"output_audio_format"`
	InputAudioTranscription InputAudioTranscription `json:"input_audio_transcription"`
	TurnDetection           interface{}             `json:"turn_detection"`
	Tools                   []RealTimeTool          `json:"tools"`
	ToolChoice              string                  `json:"tool_choice"`
	Temperature             float64                 `json:"temperature"`
	//MaxResponseOutputTokens int                     `json:"max_response_output_tokens"`
}

type InputAudioTranscription struct {
	Model string `json:"model"`
}

type RealTimeTool struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}

type RealtimeItem struct {
	Id        string            `json:"id"`
	Type      string            `json:"type"`
	Status    string            `json:"status"`
	Role      string            `json:"role"`
	Content   []RealtimeContent `json:"content"`
	Name      *string           `json:"name,omitempty"`
	ToolCalls any               `json:"tool_calls,omitempty"`
	CallId    string            `json:"call_id,omitempty"`
}
type RealtimeContent struct {
	Type       string `json:"type"`
	Text       string `json:"text,omitempty"`
	Audio      string `json:"audio,omitempty"` // Base64-encoded audio bytes.
	Transcript string `json:"transcript,omitempty"`
}
