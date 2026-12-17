package ratio_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/pkg/modelcatalog"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

// NOTE: Fast token rates are relative to Standard at https://platform.claude.com/docs/en/build-with-claude/fast-mode#pricing
func GetClaudeSpeedRatio(model, speed string) float64 {
	if !strings.EqualFold(strings.TrimSpace(speed), "fast") {
		return 1
	}
	model, _ = modelcatalog.SimplifyOpenRouterID(strings.ToLower(strings.TrimSpace(model)))
	model, _, _ = reasoning.TrimEffortSuffix(strings.TrimSuffix(model, "-thinking"))
	switch modelcatalog.TrimSnapshotSuffix(model) {
	case "claude-opus-5", "claude-opus-5-5", "claude-fable-5-2", "claude-mythos-5-2":
		return 2
	}
	return 1
}
