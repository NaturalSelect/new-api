package ratio_setting

import (
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestConfiguredOpenAIServiceTierRatio(t *testing.T) {
	saved := ServiceTierRatio2JSONString()
	defer func() { require.NoError(t, UpdateServiceTierRatioByJSONString(saved)) }()

	require.NoError(t, UpdateServiceTierRatioByJSONString(`{"gpt-6.2-*":{"flex":0.5},"*":{"scale":2}}`))
	require.Equal(t, 0.5, GetOpenAIServiceTierRatio("gpt-6.2-sol", "FLEX", time.Time{}))
	require.Equal(t, 2.0, GetOpenAIServiceTierRatio("other-model", "scale", time.Time{}))
	require.Equal(t, 1.0, GetOpenAIServiceTierRatio("other-model", "unknown", time.Time{}))
	rates := CurrentServiceTierRates()
	for _, raw := range []string{`null`, `[]`, `{"bad*model":{"fast":2}}`, `{"a":{}}`, `{"a":null}`, `{"a":{"*":1}}`, `{"a":{"fast":null}}`, `{"a":{"fast":-1}}`, `{"a":{"fast":0}}`, `{"a":{"fast":1," FAST ":2}}`} {
		require.Error(t, UpdateServiceTierRatioByJSONString(raw), raw)
		require.Same(t, rates, CurrentServiceTierRates())
	}
	require.NoError(t, UpdateServiceTierRatioByJSONString(`{"*":{"flex":0.8},"gpt-*":{"flex":0.7},"gpt-6*":{"fast":1},"gpt-6.2-sol":{"flex":0.3}}`))
	require.Equal(t, 0.3, GetOpenAIServiceTierRatio("openai/gpt-6.2-sol-2026-12-01-high", "flex", time.Time{}))
	require.Equal(t, 0.7, GetOpenAIServiceTierRatio("gpt-6-astra", "flex", time.Time{}))
	require.Equal(t, 1.0, GetOpenAIServiceTierRatio("gpt-6-astra", "fast", time.Time{}))
	require.Equal(t, 0.8, GetOpenAIServiceTierRatio("other-model", "flex", time.Time{}))
	require.Equal(t, 1.0, GetOpenAIServiceTierRatio("other-model", "", time.Time{}))
}

func TestServiceTierSyncSnapshots(t *testing.T) {
	old := CurrentServiceTierRates()
	t.Cleanup(func() { serviceTierRates.Store(old); InvalidateExposedDataCache() })
	const synced = `{"rates":{"gpt-5.4":{"fast":4,"flex":{"input":0.5,"output":0.75}}}}`
	require.NoError(t, UpdateServiceTierSyncByJSONString(synced))
	frozen := CurrentServiceTierRates()
	require.Error(t, UpdateServiceTierSyncByJSONString(`{"rates":{"*":{"fast":3}}}`))
	require.Same(t, frozen, CurrentServiceTierRates())
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			if err := UpdateServiceTierSyncByJSONString(synced); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := UpdateServiceTierRatioByJSONString(`{"gpt-*":{"fast":2}}`); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	current := CurrentServiceTierRates()
	require.Equal(t, 4.0, frozen.Ratio(0, "gpt-5.4", "fast", time.Time{}))
	require.Equal(t, 2.0, current.Ratio(0, "gpt-5.4", "fast", time.Time{}))
	require.Equal(t, 0.75, current.Rate(0, "gpt-5.4", "flex", time.Time{}).Output)
	data := GetExposedData()
	exposed := data["service_tier_ratio"].(ServiceTierRules)
	require.NotContains(t, exposed["gpt-5.4"], "fast")
	delete(exposed["gpt-*"], "fast")
	delete(exposed["gpt-5.4"], "flex")
	layers := data["service_tier_ratio_layers"].(serviceTierRatioLayers)
	require.Equal(t, current.models, layers.Manual)
	require.Equal(t, current.synced, layers.Synced)
	delete(layers.Manual["gpt-*"], "fast")
	delete(layers.Synced["gpt-5.4"], "flex")
	delete(layers.Synced, "gpt-5.4")
	require.Len(t, current.ConfiguredTiers("gpt-5.4"), 2)
	raw, err := common.Marshal(GetExposedData()["service_tier_ratio_layers"])
	require.NoError(t, err)
	peer, err := ParseServiceTierRatioLayers(raw)
	require.NoError(t, err)
	require.Equal(t, current, peer)
	require.Same(t, current, CurrentServiceTierRates())
	require.JSONEq(t, `{"gpt-*":{"fast":2}}`, ServiceTierRatio2JSONString())
	require.NoError(t, UpdateServiceTierRatioByJSONString(`{}`))
	require.Equal(t, 4.0, CurrentServiceTierRates().Ratio(0, "gpt-5.4", "fast", time.Time{}))
}

func TestServiceTierBidirectionalAliases(t *testing.T) {
	old := CurrentServiceTierRates()
	t.Cleanup(func() { serviceTierRates.Store(old); InvalidateExposedDataCache() })
	require.NoError(t, UpdateServiceTierRatioByJSONString(`{"anthropic/claude-opus-5.5":{"premium":3},"openai/gpt-6.3-astra":{"flex":0.4}}`))
	require.NoError(t, UpdateServiceTierSyncByJSONString(`{"rates":{"claude-opus-5-5":{"premium":9},"anthropic/claude-opus-5.5":{"custom":4}}}`))
	rates := CurrentServiceTierRates()
	for _, name := range []string{"anthropic/claude-opus-5.5", "claude-opus-5.5", "CLAUDE-OPUS-5-5", "claude-opus-5-5-20261220"} {
		rate, manual := rates.ConfiguredRate(name, "premium")
		require.True(t, manual, name)
		require.Equal(t, 3.0, rate.Input)
		require.Equal(t, 4.0, rates.ConfiguredTiers(name)["custom"].Input, name)
	}
	require.Equal(t, 0.4, rates.ConfiguredTiers("gpt-6.3-astra")["flex"].Input)
	require.Empty(t, rates.ConfiguredTiers("other/claude-opus-5.5"))
	require.Empty(t, rates.ConfiguredTiers("openai/claude-opus-5.5"))
	require.Empty(t, rates.ConfiguredTiers("claude-opus-5-5:thinking"))
}

func TestServiceTierMappedPrecedenceAndExport(t *testing.T) {
	rates, err := ParseServiceTierRates(`{"openai/*":{"fast":3},"local*":{"flex":4},"*":{"slow":5},"gpt-5.4":{"flex":2,"exact":7},"local":{"exact":8},"anthropic/claude-opus-5-5":{"custom":6}}`)
	require.NoError(t, err)
	rates.synced = ServiceTierRules{"local": {"fast": UniformServiceTierRate(9), "flex": UniformServiceTierRate(9), "slow": UniformServiceTierRate(9)}, "gpt-5.4": {"fast": UniformServiceTierRate(2)}, "o3-mini": {"fast": UniformServiceTierRate(2)}}
	for tier, want := range map[string]float64{"fast": 3, "flex": 2, "slow": 5, "exact": 8} {
		require.Equal(t, want, rates.RateForModels(0, "local", "gpt-5.4", tier, time.Time{}).Input, tier)
	}
	require.Equal(t, 6.0, rates.ConfiguredTiers("claude-opus-5.5")["custom"].Input)
	peer, err := compileTierRules(rates.exposedRules())
	require.NoError(t, err)
	for _, name := range []string{"openai/gpt-5.4", "gpt-5.4", "o3-mini", "openai/o3-mini"} {
		require.Equal(t, 3.0, peer.ConfiguredTiers(name)["fast"].Input, name)
	}
}

func TestServiceTierRateJSON(t *testing.T) {
	var rate ServiceTierRate
	require.NoError(t, common.UnmarshalJsonStr(`{"input":3,"output":4,"cache_read":2}`, &rate))
	require.Equal(t, ServiceTierRate{Input: 3, Output: 4, CacheRead: 2, CacheWrite: 3}, rate)
	b, err := common.Marshal(rate)
	require.NoError(t, err)
	require.JSONEq(t, `{"input":3,"output":4,"cache_read":2,"cache_write":3}`, string(b))
	require.NoError(t, common.UnmarshalJsonStr(`{"input":0.5}`, &rate))
	b, err = common.Marshal(rate)
	require.NoError(t, err)
	require.Equal(t, "0.5", string(b))
	for _, raw := range []string{`null`, `1e500`, `"3"`, `{}`, `{"output":2}`, `{"input":null}`, `{"input":3,"output":null}`, `{"input":2,"cache_read":-1}`, `{"input":1,"cache_write":0}`, `{"input":1,"cost":3}`} {
		require.Error(t, common.UnmarshalJsonStr(raw, &rate), raw)
	}
}

func TestOpenAIServiceTierRatio(t *testing.T) {
	before := time.Date(2027, 3, 1, 7, 59, 59, 0, time.UTC)
	for _, tc := range []struct {
		model string
		tier  string
		want  float64
	}{
		{"gpt-6.2-astra", "fast", 2},
		{"openai/gpt-6.2-sol-2026-12-01-high", "ultrafast", 3},
		{"gpt-6.2-astra", "ultrafast", 3},
		{"gpt-6-astra", "ultrafast", 6},
		{"gpt-6.1-sol", "ultrafast", 6},
		{"gpt-5.5", "priority", 2.5},
		{"gpt-5.4", "fast", 2},
		{"gpt-4.1-mini", "priority", 1.75},
		{"gpt-4o", "fast", 1.7},
		{"gpt-4o-mini", "fast", 5.0 / 3},
		{"gpt-6.2-sol", "default", 1},
		{"gpt-6.2-sol", "auto", 1},
		{"gpt-6.2-sol", "", 1},
		{"gpt-5.4", "ultrafast", 1},
		{"another-model", "fast", 1},
	} {
		t.Run(tc.model+"/"+tc.tier, func(t *testing.T) {
			require.Equal(t, tc.want, GetOpenAIServiceTierRatio(tc.model, tc.tier, before))
		})
	}
	require.Equal(t, 6.0, GetOpenAIServiceTierRatio("gpt-6.2-sol", "ultrafast", before.Add(time.Second)))
}
