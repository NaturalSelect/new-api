package ratio_setting

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/modelcatalog"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

// NOTE: OpenAI's GPT-6.2 Ultrafast promotion ends at midnight Pacific time on March 1.
var openAIUltrafastPromotionEnd = time.Date(2027, time.March, 1, 8, 0, 0, 0, time.UTC)

// NOTE: A request keeps one immutable rate table across pre-consumption, retries and settlement.
type ServiceTierRates struct {
	models   map[string]map[string]float64
	prefixes []string
}

var serviceTierRates atomic.Pointer[ServiceTierRates]
var tierID = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)

func NormalizeServiceTier(tier string) string {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if !tierID.MatchString(tier) {
		return ""
	}
	return tier
}

func init() {
	serviceTierRates.Store(&ServiceTierRates{models: map[string]map[string]float64{}})
}

func CurrentServiceTierRates() *ServiceTierRates {
	return serviceTierRates.Load()
}

func ParseServiceTierRates(raw string) (*ServiceTierRates, error) {
	var rules map[string]map[string]float64
	if err := common.UnmarshalJsonStr(raw, &rules); err != nil || rules == nil {
		return nil, fmt.Errorf("expected a JSON object of model patterns and service tier ratios")
	}
	rates := &ServiceTierRates{models: make(map[string]map[string]float64, len(rules))}
	for pattern, tiers := range rules {
		model := strings.ToLower(strings.TrimSpace(pattern))
		if model == "" || strings.Contains(strings.TrimSuffix(model, "*"), "*") || len(tiers) == 0 || rates.models[model] != nil {
			return nil, fmt.Errorf("invalid or duplicate model pattern %q", pattern)
		}
		rates.models[model] = make(map[string]float64, len(tiers))
		if strings.HasSuffix(model, "*") {
			rates.prefixes = append(rates.prefixes, strings.TrimSuffix(model, "*"))
		}
		for name, ratio := range tiers {
			tier := NormalizeServiceTier(name)
			if tier == "" || ratio <= 0 || rates.models[model][tier] != 0 {
				return nil, fmt.Errorf("invalid or duplicate service tier %q for %q: expected a positive multiplier", name, pattern)
			}
			rates.models[model][tier] = ratio
		}
	}
	sort.Slice(rates.prefixes, func(i, j int) bool {
		a, b := rates.prefixes[i], rates.prefixes[j]
		if len(a) == len(b) {
			return a < b
		}
		return len(a) > len(b)
	})
	return rates, nil
}

func ServiceTierRatio2JSONString() string {
	data, _ := common.Marshal(CurrentServiceTierRates().models)
	return string(data)
}

func UpdateServiceTierRatioByJSONString(raw string) error {
	rates, err := ParseServiceTierRates(raw)
	if err != nil {
		return err
	}
	serviceTierRates.Store(rates)
	return nil
}

func (rates *ServiceTierRates) Ratio(channelType int, model, tier string, startedAt time.Time) float64 {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if tier == "" {
		return 1
	}
	model = strings.ToLower(strings.TrimSpace(model))
	_, base := reasoning.ParseOpenAIReasoningEffortFromModelSuffix(strings.TrimPrefix(model, "openai/"))
	base = modelcatalog.TrimSnapshotSuffix(base)
	if ratio := rates.models[model][tier]; ratio > 0 {
		return ratio
	}
	if ratio := rates.models[base][tier]; ratio > 0 {
		return ratio
	}
	for _, prefix := range rates.prefixes {
		if strings.HasPrefix(model, prefix) || strings.HasPrefix(base, prefix) {
			if ratio := rates.models[prefix+"*"][tier]; ratio > 0 {
				return ratio
			}
		}
	}
	if channelType != constant.ChannelTypeOpenAI && channelType != constant.ChannelTypeCodex {
		return 1
	}
	return defaultOpenAIServiceTierRatio(base, tier, startedAt)
}

func GetOpenAIServiceTierRatio(model, tier string, startedAt time.Time) float64 {
	return CurrentServiceTierRates().Ratio(constant.ChannelTypeOpenAI, model, tier, startedAt)
}

// NOTE: Ratios are relative to Standard token prices at https://developers.openai.com/api/docs/pricing/
func defaultOpenAIServiceTierRatio(model, tier string, startedAt time.Time) float64 {
	if tier != "fast" && tier != "priority" && tier != "ultrafast" {
		return 1
	}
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
