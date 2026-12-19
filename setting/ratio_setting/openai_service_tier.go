package ratio_setting

import (
	"fmt"
	"iter"
	"maps"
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

type ServiceTierRate struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

func UniformServiceTierRate(ratio float64) ServiceTierRate {
	return ServiceTierRate{Input: ratio, Output: ratio, CacheRead: ratio, CacheWrite: ratio}
}

func (r ServiceTierRate) Uniform() bool {
	return r == UniformServiceTierRate(r.Input)
}

func (r ServiceTierRate) MarshalJSON() ([]byte, error) {
	if r.Uniform() {
		return common.Marshal(r.Input)
	}
	type fields ServiceTierRate
	return common.Marshal(fields(r))
}

func (r *ServiceTierRate) UnmarshalJSON(data []byte) error {
	if common.GetJsonType(data) != "object" {
		var value float64
		if err := common.Unmarshal(data, &value); err != nil || value <= 0 {
			return fmt.Errorf("expected a positive service tier multiplier")
		}
		*r = UniformServiceTierRate(value)
		return nil
	}
	var fields map[string]float64
	if err := common.Unmarshal(data, &fields); err != nil || fields["input"] <= 0 {
		return fmt.Errorf("expected a positive input multiplier")
	}
	rate := UniformServiceTierRate(fields["input"])
	for key, value := range fields {
		if value <= 0 {
			return fmt.Errorf("expected a positive %s multiplier", key)
		}
		switch key {
		case "input":
		case "output":
			rate.Output = value
		case "cache_read":
			rate.CacheRead = value
		case "cache_write":
			rate.CacheWrite = value
		default:
			return fmt.Errorf("unknown service tier dimension %q", key)
		}
	}
	*r = rate
	return nil
}

type ServiceTierRules map[string]map[string]ServiceTierRate

// NOTE: A request keeps one immutable rate table across pre-consumption, retries and settlement.
type ServiceTierRates struct {
	models   ServiceTierRules
	prefixes []string
	synced   ServiceTierRules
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
	serviceTierRates.Store(&ServiceTierRates{models: ServiceTierRules{}, synced: ServiceTierRules{}})
}

func CurrentServiceTierRates() *ServiceTierRates {
	return serviceTierRates.Load()
}

func ParseServiceTierRates(raw string) (*ServiceTierRates, error) {
	var rules ServiceTierRules
	if err := common.UnmarshalJsonStr(raw, &rules); err != nil || rules == nil {
		return nil, fmt.Errorf("expected a JSON object of model patterns and service tier ratios")
	}
	return compileTierRules(rules)
}

func compileTierRules(rules ServiceTierRules) (*ServiceTierRates, error) {
	rates := &ServiceTierRates{models: make(ServiceTierRules, len(rules))}
	for pattern, tiers := range rules {
		model := strings.ToLower(strings.TrimSpace(pattern))
		if model == "" || strings.Contains(strings.TrimSuffix(model, "*"), "*") || len(tiers) == 0 || rates.models[model] != nil {
			return nil, fmt.Errorf("invalid or duplicate model pattern %q", pattern)
		}
		rates.models[model] = make(map[string]ServiceTierRate, len(tiers))
		if strings.HasSuffix(model, "*") {
			rates.prefixes = append(rates.prefixes, strings.TrimSuffix(model, "*"))
		}
		for name, ratio := range tiers {
			tier := NormalizeServiceTier(name)
			if tier == "" || rates.models[model][tier].Input != 0 {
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
	for {
		old := CurrentServiceTierRates()
		rates.synced = old.synced
		if serviceTierRates.CompareAndSwap(old, rates) {
			InvalidateExposedDataCache()
			return nil
		}
	}
}

const ServiceTierSyncOption = "ServiceTierSync"

func ExactTierModel(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || strings.ContainsAny(name, "*?") {
		return "", fmt.Errorf("service tier sync requires exact model names")
	}
	return name, nil
}

func (rules ServiceTierRules) ExactRules() (ServiceTierRules, error) {
	rates, err := compileTierRules(rules)
	if err != nil {
		return nil, err
	}
	for name := range rates.models {
		if _, err := ExactTierModel(name); err != nil {
			return nil, err
		}
	}
	return rates.models, nil
}

func UpdateServiceTierSyncByJSONString(raw string) error {
	var config struct {
		Rates ServiceTierRules `json:"rates"`
	}
	if err := common.UnmarshalJsonStr(raw, &config); err != nil || config.Rates == nil {
		return fmt.Errorf("invalid service tier sync rates")
	}
	rules, err := config.Rates.ExactRules()
	if err != nil {
		return err
	}
	for {
		old := CurrentServiceTierRates()
		next := *old
		next.synced = rules
		if serviceTierRates.CompareAndSwap(old, &next) {
			InvalidateExposedDataCache()
			return nil
		}
	}
}

func baseTierModel(model string) string {
	_, base := reasoning.ParseOpenAIReasoningEffortFromModelSuffix(strings.TrimPrefix(model, "openai/"))
	return modelcatalog.TrimSnapshotSuffix(base)
}

func (rates *ServiceTierRates) matchingRules(model string) iter.Seq2[map[string]ServiceTierRate, bool] {
	model = strings.ToLower(strings.TrimSpace(model))
	base := baseTierModel(model)
	names := []string{model}
	if base != model {
		names = append(names, base)
	}
	// NOTE: OpenRouter routes by full ID, but its price sync also accepts Claude's local dash spelling.
	if strings.HasPrefix(base, "anthropic/claude-") || strings.HasPrefix(base, "claude-") {
		if local, ok := modelcatalog.SimplifyOpenRouterID(base); ok {
			slug := strings.TrimPrefix(base, "anthropic/")
			if slug != base {
				names = append(names, slug)
			}
			if local != slug {
				names = append(names, local)
			}
		}
	}
	return func(yield func(map[string]ServiceTierRate, bool) bool) {
		for _, name := range names {
			if !yield(rates.models[name], true) {
				return
			}
		}
		for _, prefix := range rates.prefixes {
			for _, name := range names {
				if strings.HasPrefix(name, prefix) {
					if !yield(rates.models[prefix+"*"], true) {
						return
					}
					break
				}
			}
		}
		for _, name := range names {
			if !yield(rates.synced[name], false) {
				return
			}
		}
	}
}

func (rates *ServiceTierRates) ConfiguredRate(model, tier string) (ServiceTierRate, bool) {
	tier = NormalizeServiceTier(tier)
	for rules, manual := range rates.matchingRules(model) {
		if rate, ok := rules[tier]; ok {
			return rate, manual
		}
	}
	return ServiceTierRate{}, false
}

func (rates *ServiceTierRates) ConfiguredTiers(model string) map[string]ServiceTierRate {
	result := make(map[string]ServiceTierRate)
	for rules := range rates.matchingRules(model) {
		for tier, rate := range rules {
			if _, found := result[tier]; !found {
				result[tier] = rate
			}
		}
	}
	return result
}

func (rates *ServiceTierRates) exposedRules() ServiceTierRules {
	result := make(ServiceTierRules, len(rates.models))
	for pattern, tiers := range rates.models {
		result[pattern] = maps.Clone(tiers)
	}
	for model, tiers := range rates.synced {
		for tier, rate := range tiers {
			if _, manual := rates.ConfiguredRate(model, tier); manual {
				continue
			}
			if result[model] == nil {
				result[model] = make(map[string]ServiceTierRate)
			}
			result[model][tier] = rate
		}
	}
	return result
}

func (rates *ServiceTierRates) Rate(channelType int, model, tier string, startedAt time.Time) ServiceTierRate {
	if rate, _ := rates.ConfiguredRate(model, tier); rate.Input > 0 {
		return rate
	}
	if channelType == constant.ChannelTypeOpenAI || channelType == constant.ChannelTypeCodex {
		base := baseTierModel(strings.ToLower(strings.TrimSpace(model)))
		return UniformServiceTierRate(defaultOpenAIServiceTierRatio(base, NormalizeServiceTier(tier), startedAt))
	}
	return UniformServiceTierRate(1)
}

func (rates *ServiceTierRates) Ratio(channelType int, model, tier string, startedAt time.Time) float64 {
	return rates.Rate(channelType, model, tier, startedAt).Input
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
