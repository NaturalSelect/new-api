package openaicompat

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestChatCompletionsRequestToResponsesRequestMapsWebSearchOptions(t *testing.T) {
	t.Parallel()

	req := &dto.GeneralOpenAIRequest{
		Model:    "gpt-4o",
		Messages: []dto.Message{{Role: "user", Content: "latest news"}},
		WebSearchOptions: &dto.WebSearchOptions{
			SearchContextSize: "high",
			UserLocation:      json.RawMessage(`{"type":"approximate"}`),
		},
	}

	out, err := ChatCompletionsRequestToResponsesRequest(req)
	require.NoError(t, err)
	require.NotEmpty(t, out.Tools)

	var tools []map[string]any
	require.NoError(t, common.Unmarshal(out.Tools, &tools))
	require.Len(t, tools, 1)
	require.Equal(t, dto.BuildInToolWebSearchPreview, tools[0]["type"])
	require.Equal(t, "high", tools[0]["search_context_size"])
	require.Equal(t, map[string]any{"type": "approximate"}, tools[0]["user_location"])
}

func TestChatCompletionsRequestToResponsesRequestDoesNotDuplicateWebSearchTool(t *testing.T) {
	t.Parallel()

	req := &dto.GeneralOpenAIRequest{
		Model:    "gpt-4o",
		Messages: []dto.Message{{Role: "user", Content: "latest news"}},
		Tools: []dto.ToolCallRequest{
			{Type: dto.BuildInToolWebSearchPreview},
		},
		WebSearchOptions: &dto.WebSearchOptions{
			SearchContextSize: "medium",
		},
	}

	out, err := ChatCompletionsRequestToResponsesRequest(req)
	require.NoError(t, err)

	var tools []map[string]any
	require.NoError(t, common.Unmarshal(out.Tools, &tools))
	require.Len(t, tools, 1)
}

func TestResponsesResponseToChatCompletionsResponseExtractsDeduplicatedAnnotations(t *testing.T) {
	t.Parallel()

	raw := `{
		"id": "resp_web_1",
		"created_at": 1700000000,
		"model": "gpt-4o",
		"output": [
			{
				"type": "message",
				"role": "assistant",
				"content": [
					{
						"type": "output_text",
						"text": "Result with sources.",
						"annotations": [
							{
								"type": "url_citation",
								"url": "https://example.com/a",
								"title": "Example A",
								"start_index": 0,
								"end_index": 6
							},
							{
								"type": "url_citation",
								"url": "https://example.com/a",
								"title": "Duplicate A"
							},
							{
								"type": "url_citation",
								"url_citation": {
									"url": "https://example.com/b",
									"title": "Example B"
								}
							},
							{
								"type": "file_citation",
								"url": "https://ignored.example"
							}
						]
					}
				]
			}
		]
	}`

	var resp dto.OpenAIResponsesResponse
	require.NoError(t, common.Unmarshal([]byte(raw), &resp))

	chatResp, _, err := ResponsesResponseToChatCompletionsResponse(&resp, "chatcmpl-1")
	require.NoError(t, err)
	require.Len(t, chatResp.Choices, 1)

	annotations := chatResp.Choices[0].Message.Annotations
	require.Len(t, annotations, 2)
	require.Equal(t, "url_citation", annotations[0].Type)
	require.NotNil(t, annotations[0].URLCitation)
	require.Equal(t, "https://example.com/a", annotations[0].URLCitation.URL)
	require.Equal(t, "Example A", annotations[0].URLCitation.Title)
	require.NotNil(t, annotations[0].URLCitation.StartIndex)
	require.Equal(t, 0, *annotations[0].URLCitation.StartIndex)
	require.NotNil(t, annotations[0].URLCitation.EndIndex)
	require.Equal(t, 6, *annotations[0].URLCitation.EndIndex)

	require.Equal(t, "https://example.com/b", annotations[1].URLCitation.URL)
	require.Equal(t, "Example B", annotations[1].URLCitation.Title)
}
