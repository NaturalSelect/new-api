package controller

import (
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/stretchr/testify/require"
)

func TestOpenRouterPricingSync(t *testing.T) {
	const body = `{"data":[
		{"id":"openai/gpt-5.4:batch","pricing":{"prompt":"0","completion":"0"}},
		{"id":"openai/gpt-5.4","pricing":{
			"prompt":"0.0000025","completion":"0.000015","input_cache_read":"0.00000025",
			"overrides":[{"min_prompt_tokens":272000,"prompt":"0.000005","completion":"0.0000225","input_cache_read":"0.0000005"}]}},
		{"id":"other/gpt-5.4","pricing":{"prompt":"0.000001","completion":"0.000003"}},
		{"id":"provider/flat","pricing":{"prompt":"0.000002","completion":"0.000008","input_cache_read":"0.0000002"}}
	]}`
	for _, simplify := range []bool{false, true} {
		data, err := convertOpenRouterToRatioData(strings.NewReader(body), simplify)
		require.NoError(t, err)
		model, flat := "openai/gpt-5.4", "provider/flat"
		if simplify {
			model, flat = "gpt-5.4", "flat"
			require.Len(t, valueMap(data["model_ratio"]), 1)
		} else {
			require.Equal(t, 0.0, valueMap(data["model_ratio"])["openai/gpt-5.4:batch"])
		}
		require.Equal(t, 1.0, valueMap(data["model_ratio"])[flat])
		require.Equal(t, 4.0, valueMap(data["completion_ratio"])[flat])
		require.Equal(t, 0.1, valueMap(data["cache_ratio"])[flat])
		require.NotContains(t, valueMap(data["model_ratio"]), model)
		require.Equal(t, "tiered_expr", valueMap(data["billing_mode"])[model])
		expr := valueMap(data["billing_expr"])[model].(string)
		require.NoError(t, billing_setting.SmokeTestExpr(expr))
		for _, tc := range []struct {
			length float64
			cost   float64
			tier   string
		}{
			{272000, 2000*2.5 + 10*15 + 270000*0.25, "standard"},
			{272001, 2001*5 + 10*22.5 + 270000*0.5, "long_context"},
		} {
			cost, trace, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{
				Len: tc.length, P: tc.length - 270000, C: 10, CR: 270000,
			})
			require.NoError(t, err)
			require.Equal(t, tc.tier, trace.MatchedTier)
			require.Equal(t, tc.cost, cost)
		}
	}
}

func TestOpenRouterContextOverridesInheritPrices(t *testing.T) {
	const body = `{"data":[{"id":"test","pricing":{
		"prompt":"0.000001","completion":"0.000003","input_cache_write":"0.000002",
		"overrides":[
			{"min_prompt_tokens":128000,"prompt":"0.000004","completion":"0.000006"},
			{"min_prompt_tokens":32000,"prompt":"0.000002","input_cache_read":"0"}
		]}}]}`
	data, err := convertOpenRouterToRatioData(strings.NewReader(body), false)
	require.NoError(t, err)
	expr := valueMap(data["billing_expr"])["test"].(string)
	for length, expected := range map[int]float64{32000: 1 + 3 + 1 + 2, 32001: 2 + 3 + 0 + 2, 128001: 2 + 6 + 0 + 2} {
		cost, _, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{Len: float64(length), P: 1, C: 1, CR: 1, CC: 1})
		require.NoError(t, err)
		require.Equal(t, expected, cost)
	}
}

func TestOpenRouterTimeOverrides(t *testing.T) {
	const body = `{"data":[{"id":"deepseek/deepseek-v4.1-flash-1017","pricing":{
		"prompt":"0.00000015","completion":"0.0000006","input_cache_read":"0.000000003",
		"overrides":[
			{"utc_days":["monday","tuesday","wednesday","thursday","friday"],"utc_start":100,"utc_end":400,
			 "prompt":"0.0000003","completion":"0.0000012","input_cache_read":"0.000000006"},
			{"utc_days":["monday","tuesday","wednesday","thursday","friday"],"utc_start":600,"utc_end":1000,
			 "prompt":"0.0000003","completion":"0.0000012","input_cache_read":"0.000000006"},
			{"utc_days":["saturday","sunday"],"prompt":"0.00000015"}
		]}},
		{"id":"wrap","pricing":{"prompt":"0.000001","completion":"0.000002","overrides":[
			{"utc_start":2330,"utc_end":30,"prompt":"0.000003"},
			{"utc_start":0,"utc_end":100,"min_prompt_tokens":5,"completion":"0"}
		]}}]}`
	data, err := convertOpenRouterToRatioData(strings.NewReader(body), true)
	require.NoError(t, err)
	expressions := valueMap(data["billing_expr"])
	for _, expr := range expressions {
		require.NoError(t, billing_setting.SmokeTestExpr(expr.(string)))
	}
	check := func(model string, day, clock int, length, expected float64) {
		t.Helper()
		at := strings.NewReplacer(`weekday("UTC")`, strconv.Itoa(day), `hour("UTC")`, strconv.Itoa(clock/100), `minute("UTC")`, strconv.Itoa(clock%100))
		cost, _, err := billingexpr.RunExpr(at.Replace(expressions[model].(string)), billingexpr.TokenParams{P: 1, C: 1, CR: 1, Len: length})
		require.NoError(t, err)
		require.InDelta(t, expected, cost, 1e-9, "day=%d clock=%d", day, clock)
	}
	const flash = "deepseek-v4.1-flash-1017"
	const offPeak = 0.15 + 0.6 + 0.003
	check(flash, 1, 59, 2, offPeak)
	check(flash, 1, 100, 2, 2*offPeak)
	check(flash, 1, 400, 2, offPeak)
	check(flash, 5, 600, 2, 2*offPeak)
	check(flash, 5, 1000, 2, offPeak)
	check(flash, 0, 600, 2, offPeak)
	check(flash, 6, 100, 2, offPeak)
	check("wrap", 1, 2329, 5, 3)
	check("wrap", 1, 2330, 5, 5)
	check("wrap", 1, 0, 5, 5)
	check("wrap", 1, 0, 6, 3)
	check("wrap", 1, 30, 6, 1)
}
