package gemini

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func intPtr(v int) *int {
	return &v
}

func strPtr(s string) *string {
	return &s
}

func TestResponseGeminiChat2OpenAIEmitsDeduplicatedAnnotations(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	raw := `{
		"candidates": [
			{
				"index": 0,
				"content": {
					"role": "model",
					"parts": [{"text": "Go 1.24 was released."}]
				},
				"finishReason": "STOP",
				"groundingMetadata": {
					"webSearchQueries": ["go 1.24 release"],
					"groundingChunks": [
						{"web": {"uri": "https://go.dev/doc/go1.24", "title": "Go 1.24 Release Notes"}},
						{"web": {"uri": "https://go.dev/doc/go1.24", "title": "Duplicate entry"}},
						{"web": {"uri": "", "title": "Empty URI"}}
					],
					"groundingSupports": [
						{
							"segment": {"startIndex": 0, "endIndex": 21, "text": "Go 1.24 was released."},
							"groundingChunkIndices": [0]
						}
					]
				},
				"urlContextMetadata": {
					"urlMetadata": [
						{"retrievedUrl": "https://go.dev/doc/go1.24", "urlRetrievalStatus": "URL_RETRIEVAL_STATUS_SUCCESS"},
						{"retrievedUrl": "https://go.dev/blog", "urlRetrievalStatus": "URL_RETRIEVAL_STATUS_SUCCESS"},
						{"retrievedUrl": "https://blocked.example", "urlRetrievalStatus": "URL_RETRIEVAL_STATUS_ERROR"}
					]
				}
			}
		]
	}`

	var geminiResp dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal([]byte(raw), &geminiResp))

	openaiResp := responseGeminiChat2OpenAI(c, &geminiResp)
	require.Len(t, openaiResp.Choices, 1)

	annotations := openaiResp.Choices[0].Message.Annotations
	require.Len(t, annotations, 2)

	require.Equal(t, "url_citation", annotations[0].Type)
	require.NotNil(t, annotations[0].URLCitation)
	require.Equal(t, "https://go.dev/doc/go1.24", annotations[0].URLCitation.URL)
	require.Equal(t, "Go 1.24 Release Notes", annotations[0].URLCitation.Title)
	require.Equal(t, intPtr(0), annotations[0].URLCitation.StartIndex)
	require.Equal(t, intPtr(21), annotations[0].URLCitation.EndIndex)

	require.Equal(t, "url_citation", annotations[1].Type)
	require.NotNil(t, annotations[1].URLCitation)
	require.Equal(t, "https://go.dev/blog", annotations[1].URLCitation.URL)
	require.Empty(t, annotations[1].URLCitation.Title)
}

func TestStreamResponseGeminiChat2OpenAIEmitsAnnotationsOnEmptyTextFinalChunk(t *testing.T) {
	t.Parallel()

	geminiResp := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Index:        0,
				FinishReason: strPtr("STOP"),
				Content:      dto.GeminiChatContent{Role: "model"},
				GroundingMetadata: &dto.GeminiGroundingMetadata{
					GroundingChunks: []dto.GeminiGroundingChunk{
						{Web: &dto.GeminiGroundingWeb{URI: "https://ai.google.dev", Title: "Google AI for Developers"}},
					},
				},
			},
		},
	}

	streamResp, isStop := streamResponseGeminiChat2OpenAI(geminiResp)
	require.True(t, isStop)
	require.Len(t, streamResp.Choices, 1)

	annotations := streamResp.Choices[0].Delta.Annotations
	require.Len(t, annotations, 1)
	require.Equal(t, "url_citation", annotations[0].Type)
	require.NotNil(t, annotations[0].URLCitation)
	require.Equal(t, "https://ai.google.dev", annotations[0].URLCitation.URL)
	require.Equal(t, "Google AI for Developers", annotations[0].URLCitation.Title)
}

func TestExtractGeminiAnnotationsOmitsWhenAbsent(t *testing.T) {
	t.Parallel()

	geminiResp := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Index: 0,
				Content: dto.GeminiChatContent{
					Role:  "model",
					Parts: []dto.GeminiPart{{Text: "plain response"}},
				},
			},
		},
	}

	streamResp, isStop := streamResponseGeminiChat2OpenAI(geminiResp)
	require.False(t, isStop)
	require.Len(t, streamResp.Choices, 1)
	require.Nil(t, streamResp.Choices[0].Delta.Annotations)

	encoded, err := common.Marshal(streamResp)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), `"annotations"`)
}

func TestCovertOpenAI2GeminiMapsWebSearchOptionsToGoogleSearch(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	req := dto.GeneralOpenAIRequest{
		Model:      "gemini-2.5-flash",
		Messages:   []dto.Message{{Role: "user", Content: "latest Go release"}},
		ToolChoice: "auto",
		WebSearchOptions: &dto.WebSearchOptions{
			SearchContextSize: "medium",
		},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-2.5-flash",
		},
	}

	geminiReq, err := CovertOpenAI2Gemini(c, req, info)
	require.NoError(t, err)
	require.NotNil(t, geminiReq)
	require.Nil(t, geminiReq.ToolConfig)
	require.NotEmpty(t, geminiReq.Tools)

	var tools []dto.GeminiChatTool
	require.NoError(t, common.Unmarshal(geminiReq.Tools, &tools))

	foundGoogleSearch := false
	for _, tool := range tools {
		if tool.GoogleSearch != nil {
			foundGoogleSearch = true
		}
		require.Nil(t, tool.FunctionDeclarations)
	}
	require.True(t, foundGoogleSearch, "expected GoogleSearch tool to be enabled from WebSearchOptions")
}
