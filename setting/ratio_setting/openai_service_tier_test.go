package ratio_setting

import (
	"testing"
	"time"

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
