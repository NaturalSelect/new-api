package common

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestImageGenerationUsageRecordToolCall(t *testing.T) {
	svg := &dto.ImageSvgUsage{Model: "gpt-5.2", InputTokens: 10, OutputTokens: 30, TotalTokens: 40}
	const imageCall = dto.ResponsesOutputTypeImageGenerationCall

	tests := []struct {
		name          string
		item          *dto.ResponsesOutput
		wantToolCalls []ImageGenerationCallInfo
		wantSvgUsages []dto.ImageSvgUsage
	}{
		{
			name:          "completed call is billed with its quality and size",
			item:          &dto.ResponsesOutput{Type: imageCall, Status: "completed", Quality: "low", Size: "1024x1024"},
			wantToolCalls: []ImageGenerationCallInfo{{Quality: "low", Size: "1024x1024"}},
		},
		{
			name: "failed call is skipped",
			item: &dto.ResponsesOutput{Type: imageCall, Status: "failed", Quality: "high", Size: "1024x1024", SvgUsage: svg},
		},
		{
			name: "other output types are skipped",
			item: &dto.ResponsesOutput{Type: "message", Status: "completed"},
		},
		{
			name: "nil item is skipped",
			item: nil,
		},
		{
			name:          "svg usage is collected",
			item:          &dto.ResponsesOutput{Type: imageCall, Status: "completed", Quality: "medium", Size: "1536x1024", SvgUsage: svg},
			wantToolCalls: []ImageGenerationCallInfo{{Quality: "medium", Size: "1536x1024"}},
			wantSvgUsages: []dto.ImageSvgUsage{*svg},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var usage ImageGenerationUsage
			usage.RecordToolCall(tt.item)
			require.Equal(t, tt.wantToolCalls, usage.ToolCalls)
			require.Equal(t, tt.wantSvgUsages, usage.SvgUsages)
		})
	}
}

func TestImageGenerationUsageRecordOutputsPicksImageCalls(t *testing.T) {
	var usage ImageGenerationUsage
	usage.RecordOutputs([]dto.ResponsesOutput{
		{Type: "message"},
		{Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "completed", Quality: "low", Size: "1024x1024"},
		{Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "failed"},
		{Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "completed", Quality: "high", Size: "1024x1536"},
	})

	require.Equal(t, []ImageGenerationCallInfo{
		{Quality: "low", Size: "1024x1024"},
		{Quality: "high", Size: "1024x1536"},
	}, usage.ToolCalls)
}

func TestImageGenerationUsageRecordSvgUsageIgnoresEmpty(t *testing.T) {
	var usage ImageGenerationUsage
	usage.RecordSvgUsage(dto.ImageSvgUsage{Model: "gpt-5.2"})
	require.Empty(t, usage.SvgUsages)

	usage.RecordSvgUsage(dto.ImageSvgUsage{Model: "gpt-5.2", TotalTokens: 7})
	require.Len(t, usage.SvgUsages, 1)
}
