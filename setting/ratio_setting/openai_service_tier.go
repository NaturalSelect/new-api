package ratio_setting

import (
	"strings"
	"time"

	"github.com/QuantumNous/new-api/pkg/modelcatalog"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

// NOTE: OpenAI's GPT-6.2 Ultrafast promotion ends at midnight Pacific time on March 1.
var openAIUltrafastPromotionEnd = time.Date(2027, time.March, 1, 8, 0, 0, 0, time.UTC)

// NOTE: Ratios are relative to Standard token prices at https://developers.openai.com/api/docs/pricing/
func GetOpenAIServiceTierRatio(model, tier string, startedAt time.Time) float64 {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if tier != "fast" && tier != "priority" && tier != "ultrafast" {
		return 1
	}
	model = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "openai/")
	_, model = reasoning.ParseOpenAIReasoningEffortFromModelSuffix(model)
	model = modelcatalog.TrimSnapshotSuffix(model)
	if tier == "ultrafast" {
		switch model {
		case "gpt-6.2-astra", "gpt-6.2-sol":
			if startedAt.Before(openAIUltrafastPromotionEnd) {
				return 3
			}
			return 6
		case "gpt-6-astra", "gpt-6.1-sol":
			return 6
		}
		return 1
	}
	switch strings.TrimSuffix(model, "-healthcare") {
	case "gpt-4o-mini":
		return 5.0 / 3
	case "gpt-4o":
		return 1.7
	case "gpt-4.1", "gpt-4.1-mini":
		return 1.75
	case "gpt-5.5":
		return 2.5
	case "gpt-5.1", "gpt-5.2", "gpt-5.3-codex", "gpt-5.4", "gpt-5.4-mini",
		"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna",
		"gpt-6.1-sol", "gpt-6.1-terra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.3-astra":
		return 2
	}
	return 1
}
