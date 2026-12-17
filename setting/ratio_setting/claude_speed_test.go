package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaudeSpeedRatio(t *testing.T) {
	for _, tc := range []struct {
		model string
		speed string
		want  float64
	}{
		{"claude-opus-5", "fast", 2},
		{"claude-opus-5-5", "fast", 2},
		{"anthropic/claude-fable-5.2", "fast", 2},
		{"claude-mythos-5-2-20261201-high", "FAST", 2},
		{"claude-opus-5-5-thinking", "fast", 2},
		{"claude-opus-5-5", "standard", 1},
		{"claude-opus-5-5", "priority", 1},
		{"claude-opus-5-5", "", 1},
		{"claude-opus-4-6", "fast", 1},
		{"claude-sonnet-4-5", "fast", 1},
		{"gpt-6-astra", "fast", 1},
	} {
		t.Run(tc.model+"/"+tc.speed, func(t *testing.T) {
			require.Equal(t, tc.want, GetClaudeSpeedRatio(tc.model, tc.speed))
		})
	}
}
