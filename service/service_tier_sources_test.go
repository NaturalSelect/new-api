package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

type publicTierTransport func(*http.Request) (*http.Response, error)

func (f publicTierTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func publicTierFixture(t *testing.T, responses map[string]string) *http.Client {
	t.Helper()
	client := *publicTierClient
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || len(r.Header) != 0 || r.URL.User != nil {
			t.Errorf("unexpected request credentials, headers or method: %v", r)
		}
		body, ok := responses[r.URL.String()]
		if !ok {
			t.Errorf("unexpected URL: %s", r.URL)
			return nil, fmt.Errorf("unexpected URL")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return &client
}

const openAITierFixture = `
### Standard pricing data

| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-6.2-astra | $8.00 | $40.00 | $0.40 | $10.00 | $20.00 | $16.00 | $60.00 | $0.80 | $20.00 | $40.00 |
| gpt-5.4 (<272K context length) | $2.50 | $15.00 | $0.25 | - | - | $5.00 | $22.50 | $0.50 | - | - |

| Model | Input | Output | Cached input |
| --- | --- | --- | --- |
| gpt-4o-mini | $0.15 | $0.60 | $0.075 |

### Fast pricing data

| Model | Input | Output | Cached input |
| --- | --- | --- | --- |
| gpt-4o-mini | $0.25 | $1.00 | $0.125 |

### Ultrafast pricing data

| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-6.2-astra | $24.00 | $120.00 | $1.20 | $30.00 | $60.00 | $48.00 | $180.00 | $2.40 | $60.00 | $120.00 |

### Batch pricing data
#### Batch

| Model | Input | Output | Cached input |
| --- | --- | --- | --- |
| gpt-4o-mini | $0.075 | $0.30 | - |

#### Flex

| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-5.4 (<272K context length) | $1.25 | $7.50 | $0.13 | - | - | $2.50 | $11.25 | $0.25 | - | - |

Standard

### Grouped Pricing Table data

| Category | Model | Input | Output | Cached input | 30m write | 12h write |
| --- | --- | --- | --- | --- | --- | --- |
| Codex | gpt-5.3-codex | $1.75 | $14.00 | $0.175 | - | - |
| Healthcare model configurations | gpt-6.2-sol-healthcare (short context) | $2.00 | $10.00 | $0.10 | $2.50 | $5.00 |
| Healthcare model configurations | gpt-6.2-sol-healthcare (long context) | $4.00 | $15.00 | $0.20 | $5.00 | $10.00 |

Fast

### Grouped Pricing Table data

| Category | Model | Input | Output | Cached input |
| --- | --- | --- | --- | --- |
| Codex | gpt-5.3-codex | $3.50 | $28.00 | $0.35 |
| Healthcare model configurations | gpt-6.2-sol-healthcare (short context) | $4.00 | $20.00 | $0.20 |
| Healthcare model configurations | gpt-6.2-sol-healthcare (long context) | $8.00 | $30.00 | $0.40 |
`

func TestPublicTierOpenAI(t *testing.T) {
	client := publicTierFixture(t, map[string]string{openAITierPricingURL: openAITierFixture})
	models := []string{"openai/gpt-5.4", "GPT-4o-mini", "gpt-6.2-astra", "gpt-5.3-codex", "gpt-6.2-sol-healthcare", "other/gpt-5.4", "gpt-5.4-2026-03-05"}
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openai", models)
	require.NoError(t, err)
	require.Len(t, warnings, 2)
	require.Len(t, rates, 5)
	require.Equal(t, publicTierRates{"flex": {Input: 0.5, Output: 0.5, CacheRead: 0.52, CacheWrite: 0.5}}, rates["openai/gpt-5.4"])
	require.Equal(t, publicTierRates{"ultrafast": ratio_setting.UniformServiceTierRate(3)}, rates["gpt-6.2-astra"])
	for model, multiplier := range map[string]float64{"GPT-4o-mini": 5.0 / 3, "gpt-5.3-codex": 2, "gpt-6.2-sol-healthcare": 2} {
		rate := ratio_setting.UniformServiceTierRate(multiplier)
		require.Equal(t, publicTierRates{"fast": rate, "priority": rate}, rates[model])
	}
}

func TestPublicTierOpenAINewTier(t *testing.T) {
	tables := parseOpenAITierPrices(strings.ReplaceAll(openAITierFixture, "Fast pricing data", "Burst-V2 pricing data"))
	rates, warnings := resolvePublicTierRates("gpt-4o-mini", []publicTierTable{tables["gpt-4o-mini"]})
	require.Empty(t, warnings)
	require.Equal(t, publicTierRates{"burst-v2": ratio_setting.UniformServiceTierRate(5.0 / 3)}, rates)
}

func TestPublicTierOpenAIRejectsConditionalPrices(t *testing.T) {
	markdown := `
### Standard pricing data
| Model | Input | Cached input | Output |
| gpt-a | $1 | - | $3 |
| gpt-b | $1 | - | $3 |
| gpt-c | $1 | - | $3 |
### Priority pricing data
| Model | Input | Cached input | Output |
| gpt-a | $2 | - | $9 |
| gpt-b | $2 (for eligible requests only) | - | $9 |
| gpt-c (>272K context length) | $2 | - | $9 |
| Model | Training | Input | Output | Cached input |
| gpt-c | $1 | $2 | $9 | - |
`
	client := publicTierFixture(t, map[string]string{openAITierPricingURL: markdown})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openai", []string{"gpt-a", "gpt-b", "gpt-c"})
	require.NoError(t, err)
	require.Len(t, warnings, 2)
	require.Len(t, rates, 1)
	require.Equal(t, ratio_setting.ServiceTierRate{Input: 2, Output: 3, CacheRead: 2, CacheWrite: 2}, rates["gpt-a"]["fast"])
}

const openRouterTierFixture = `{"data":{"id":"openai/gpt-5.5","endpoints":[
{"name":"OpenAI | openai/gpt-5.5-20260423","model_id":"openai/gpt-5.5","provider_name":"OpenAI","tag":"openai/fast","service_tier":"priority","pricing":{"prompt":"0.0000125","completion":"0.000075","input_cache_read":"0.00000125","overrides":[{"min_prompt_tokens":272000,"prompt":"0.000025"}]}},
{"name":"Azure | openai/gpt-5.5-20260423","model_id":"openai/gpt-5.5","provider_name":"Azure","tag":"azure","service_tier":null,"pricing":{"prompt":"0.000004","completion":"0.00003"}},
{"name":"OpenAI | openai/gpt-5.5-20260423","model_id":"openai/gpt-5.5","provider_name":"OpenAI","tag":"openai","service_tier":null,"pricing":{"prompt":"0.000005","completion":"0.00003","input_cache_read":"0.0000005"}}
]}}`

func TestPublicTierOpenRouter(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL:                               `{"data":[{"id":"openai/gpt-5.5","canonical_slug":"openai/gpt-5.5-20260423"},{"id":"a/ambiguous"},{"id":"b/ambiguous"},{"id":"../invalid"}]}`,
		openRouterTierModelsURL + "/openai/gpt-5.5/endpoints": openRouterTierFixture,
	})
	var calls atomic.Int32
	transport := client.Transport
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return transport.RoundTrip(r)
	})
	models := []string{"gpt-5.5", "openai/gpt-5.5", "gpt-5.5-20260423", "ambiguous", "invalid", "../test", "openai/foo?bar", "https://example.com"}
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", models)
	require.NoError(t, err)
	require.Len(t, rates, 2)
	require.Len(t, warnings, 6)
	require.EqualValues(t, 2, calls.Load())
	rate := ratio_setting.UniformServiceTierRate(2.5)
	require.Equal(t, publicTierRates{"fast": rate, "priority": rate}, rates["gpt-5.5"])
	require.Equal(t, rates["gpt-5.5"], rates["openai/gpt-5.5"])
}

const claudeTierIndex = `{"data":[{"id":"anthropic/claude-opus-5.5"},{"id":"anthropic/claude-opus-5.5:batch"}]}`
const claudeTierEndpoints = `{"data":{"id":"anthropic/claude-opus-5.5","endpoints":[
{"name":"Anthropic | anthropic/claude-opus-5.5-20260921","model_id":"anthropic/claude-opus-5.5","provider_name":"Anthropic","tag":"anthropic","service_tier":null,"pricing":{"prompt":"0.000004","completion":"0.00002","input_cache_read":"0.0000002","input_cache_write":"0.000005","input_cache_write_1h":"0.000008"}},
{"name":"Anthropic | anthropic/claude-opus-5.5-20260921","model_id":"anthropic/claude-opus-5.5","provider_name":"Anthropic","tag":"anthropic/fast","service_tier":"priority","pricing":{"prompt":"0.000008","completion":"0.00004","input_cache_read":"0.0000004","input_cache_write":"0.00001","input_cache_write_1h":"0.000016"}},
{"name":"Amazon Bedrock | anthropic/claude-opus-5.5-20260921","provider_name":"Amazon Bedrock","tag":"amazon-bedrock","pricing":{"prompt":"0.000003","completion":"0.00001"}}
]}}`

func TestPublicTierOpenRouterClaudeAliases(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL: claudeTierIndex,
		openRouterTierModelsURL + "/anthropic/claude-opus-5.5/endpoints": claudeTierEndpoints,
	})
	models := []string{"claude-opus-5-5", "claude-opus-5.5", "anthropic/claude-opus-5.5"}
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", models)
	require.NoError(t, err)
	require.Empty(t, warnings)
	double := ratio_setting.UniformServiceTierRate(2)
	for _, name := range models {
		require.Equal(t, publicTierRates{"fast": double, "priority": double}, rates[name])
	}
	_, _, err = fetchPublicTierRates(t.Context(), client, "anthropic", models)
	require.ErrorContains(t, err, "unsupported")
}

func TestPublicTierOpenRouterClaudeAmbiguousAndConflictingRates(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL: `{"data":[{"id":"anthropic/claude-opus-5.5"},{"id":"other/claude-opus-5-5"}]}`,
		openRouterTierModelsURL + "/anthropic/claude-opus-5.5/endpoints": strings.Replace(claudeTierEndpoints, "0.000016", "0.000024", 1),
	})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{"claude-opus-5-5", "anthropic/claude-opus-5.5"})
	require.NoError(t, err)
	require.Empty(t, rates)
	require.Len(t, warnings, 2)
	require.Contains(t, warnings[0], "conflicting prices")
	require.Contains(t, warnings[1], "ambiguous")
}

func TestPublicTierOpenRouterDeploymentIsolation(t *testing.T) {
	data := `{"data":{"id":"a/model","endpoints":[
{"name":"A | v1","provider_name":"A","service_tier":null,"pricing":{"prompt":"2","completion":"4","input_cache_read":"0.5","input_cache_write":"3"}},
{"name":"A | v1","provider_name":"A","service_tier":"turbo-v2","pricing":{"prompt":"4","completion":"12","input_cache_read":"2","input_cache_write":"15"}},
{"name":"A | v2","provider_name":"A","service_tier":"flex","pricing":{"prompt":"1","completion":"2"}},
{"name":"A | v1","provider_name":"B","service_tier":"ultrafast","pricing":{"prompt":"6","completion":"12"}},
{"name":"A | v1","provider_name":"A","service_tier":"priority","pricing":{"prompt":"4","completion":"8"}},
{"name":"A | v1","provider_name":"A","service_tier":"fast","pricing":{"prompt":"6","completion":"12"}},
{"name":"A | v1","provider_name":"A","service_tier":"bad","pricing":{"prompt":"NaN","completion":"2"}},
{"name":"A | v1","provider_name":"A","service_tier":"zero","pricing":{"prompt":"0","completion":"2"}},
{"name":"A | v1","provider_name":"A","service_tier":"infinite","pricing":{"prompt":"1","completion":"Inf"}},
{"name":"A | v1","provider_name":"A","service_tier":"batch","pricing":{"prompt":"1","completion":"2"}}
]}}`
	client := publicTierFixture(t, map[string]string{openRouterTierModelsURL + "/a/model/endpoints": data})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{"a/model"})
	require.NoError(t, err)
	require.Len(t, warnings, 6)
	require.Equal(t, publicTierRates{"turbo-v2": {Input: 2, Output: 3, CacheRead: 4, CacheWrite: 5}}, rates["a/model"])
}

func TestPublicTierOpenRouterPartialLookup(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL:                               `{"data":[]}`,
		openRouterTierModelsURL + "/openai/gpt-5.5/endpoints": openRouterTierFixture,
		openRouterTierModelsURL + "/openai/gpt-5.4/endpoints": openRouterTierFixture,
		openRouterTierModelsURL + "/a/model/endpoints": `{"data":{"id":"a/model","endpoints":[
			{"provider_name":"A","service_tier":null,"pricing":{"prompt":"1","completion":"2"}},
			{"provider_name":"A","service_tier":"flex","pricing":{"prompt":"0.5","completion":"1"}},
			{"provider_name":"B","service_tier":null,"pricing":{"prompt":"2","completion":"4"}},
			{"provider_name":"B","service_tier":"flex","pricing":{"prompt":"1.5","completion":"3"}}
		]}}`,
	})
	models := []string{"openai/gpt-5.5", "openai/gpt-5.4", "a/model", "gpt-5.5"}
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", models)
	require.NoError(t, err)
	require.Len(t, rates, 1)
	require.Contains(t, rates, "openai/gpt-5.5")
	require.Len(t, warnings, 3)
	require.Contains(t, warnings[0], "conflicting prices")
	require.Contains(t, warnings[1], "model index")
	require.Contains(t, warnings[2], "model ID mismatch")
}

func TestPublicTierRequestBoundaries(t *testing.T) {
	_, _, err := FetchPublicServiceTierRates(t.Context(), "openai", nil)
	require.Error(t, err)
	_, _, err = FetchPublicServiceTierRates(t.Context(), "other", []string{"model"})
	require.Error(t, err)
	client := publicTierFixture(t, map[string]string{openAITierPricingURL: "abcd"})
	_, err = readTierData(t.Context(), client, openAITierPricingURL, 3)
	require.ErrorContains(t, err, "exceeds")
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, openAITierPricingURL, r.URL.String())
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.com/"}}, Body: http.NoBody}, nil
	})
	_, _, err = fetchPublicTierRates(t.Context(), client, "openai", []string{"model"})
	require.ErrorContains(t, err, "302")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	_, _, err = fetchPublicTierRates(ctx, client, "openrouter", []string{"a/model"})
	require.ErrorIs(t, err, context.Canceled)
}
