package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	require.Len(t, warnings, 3)
	require.Len(t, rates, 4)
	// NOTE: Cached input is 0.13/0.25 = 0.52 for short context but 0.25/0.50 = 0.5 for long.
	require.NotContains(t, rates, "openai/gpt-5.4")
	require.Contains(t, strings.Join(warnings, "\n"), "openai/gpt-5.4: skipped flex (conflicting prices")
	require.Equal(t, publicTierRates{"ultrafast": ratio_setting.UniformServiceTierRate(3)}, rates["gpt-6.2-astra"])
	for model, multiplier := range map[string]float64{"GPT-4o-mini": 5.0 / 3, "gpt-5.3-codex": 2, "gpt-6.2-sol-healthcare": 2} {
		rate := ratio_setting.UniformServiceTierRate(multiplier)
		require.Equal(t, publicTierRates{"fast": rate, "priority": rate}, rates[model])
	}
}

func TestPublicTierOpenAINewTier(t *testing.T) {
	tables := parseOpenAITierPrices(strings.ReplaceAll(openAITierFixture, "Fast pricing data", "Burst-V2 pricing data"))
	rates, warnings := resolvePublicTierRates("gpt-4o-mini", tables["gpt-4o-mini"])
	require.Empty(t, warnings)
	require.Equal(t, publicTierRates{"burst-v2": ratio_setting.UniformServiceTierRate(5.0 / 3)}, rates)
}

func TestPublicTierOpenAIContextPairing(t *testing.T) {
	const markdown = `
### Standard pricing data
| Model | Input | Output | Cached input | Long context input | Long context output | Long context cached input |
| gpt-mixed | $2 | $4 | $0.5 | $6 | $8 | $1 |
| gpt-short | $2 | $4 | $0.5 | - | - | - |
| gpt-long | - | - | - | $6 | $8 | $1 |
### Priority pricing data
| Model | Input | Output | Cached input |
| gpt-mixed (short context) | $4 | $12 | $2 |
| gpt-mixed (long context) | $12 | $24 | $4 |
| gpt-short | $4 | $12 | $2 |
| gpt-long (long context) | $12 | $24 | $4 |
### Flex pricing data
| Model | Input | Output | Cached input |
| gpt-mixed | $1 | $2 | $0.25 |
`
	models := []string{"gpt-mixed", "gpt-short", "gpt-long"}
	client := publicTierFixture(t, map[string]string{openAITierPricingURL: markdown})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openai", models)
	require.NoError(t, err)
	require.Empty(t, warnings)
	for _, model := range models {
		want := ratio_setting.ServiceTierRate{Input: 2, Output: 3, CacheRead: 4, CacheWrite: 2}
		require.Equal(t, want, rates[model]["fast"])
		require.Equal(t, want, rates[model]["priority"])
	}

	// NOTE: A bad long-context pair invalidates both speed aliases, but not an independent tier.
	for _, tc := range []struct{ name, from, to, reason string }{
		{"missing standard", "$6 | $8 | $1", "- | - | -", "missing standard"},
		{"missing cache standard", "$6 | $8 | $1", "$6 | $8 | -", "missing standard cache"},
		{"zero standard", "$6 | $8 | $1", "$6 | $0 | $1", "non-positive"},
		{"negative tier", "$12 | $24 | $4", "$-12 | $24 | $4", "non-positive"},
		{"explicit zero cache", "$12 | $24 | $4", "$12 | $24 | $0", "non-positive"},
		{"different output ratio", "$12 | $24 | $4", "$12 | $16 | $4", "conflicting prices"},
		{"duplicate long row", "$12 | $24 | $4 |", "$12 | $24 | $4 |\n| gpt-mixed (long context) | $24 | $24 | $4 |", "conflicting prices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := strings.Replace(markdown, tc.from, tc.to, 1)
			client := publicTierFixture(t, map[string]string{openAITierPricingURL: fixture})
			rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openai", []string{"gpt-mixed"})
			require.NoError(t, err)
			require.Equal(t, publicTierRates{"flex": ratio_setting.UniformServiceTierRate(0.5)}, rates["gpt-mixed"])
			require.Len(t, warnings, 1)
			require.Contains(t, warnings[0], "gpt-mixed: skipped fast")
			require.Contains(t, warnings[0], tc.reason)
		})
	}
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
| Model | Input | Output | Long context training |
| gpt-c | $2 | $9 | $1 |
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
{"name":"OpenAI | openai/gpt-5.5-20260423","model_id":"openai/gpt-5.5","provider_name":"OpenAI","tag":"openai","service_tier":null,"pricing":{"prompt":"0.000005","completion":"0.00003","input_cache_read":"0.0000005","overrides":[{"min_prompt_tokens":272000,"prompt":"0.00001"}]}}
]}}`

func TestPublicTierOpenRouterContextConflict(t *testing.T) {
	const id = "openai/gpt-5.5"
	for _, data := range []string{
		strings.Replace(openRouterTierFixture, `"prompt":"0.000025"`, `"prompt":"0.00003"`, 1),
		strings.Replace(openRouterTierFixture, `"min_prompt_tokens":272000`, `"min_prompt_tokens":128000`, 1),
		strings.Replace(openRouterTierFixture, `"min_prompt_tokens":272000`, `"utc_start":0`, 1),
	} {
		client := publicTierFixture(t, map[string]string{openRouterTierModelsURL + "/" + id + "/endpoints": data})
		rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{id, id + ":batch"})
		require.NoError(t, err)
		require.Empty(t, rates)
		require.Len(t, warnings, 2)
		require.Contains(t, strings.Join(warnings, " "), "conflicting prices")
	}
}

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

func TestPublicTierOpenRouterRegionalTags(t *testing.T) {
	const model = "meta-llama/llama-3.3-70b-instruct"
	const fixture = `{"data":{"id":"meta-llama/llama-3.3-70b-instruct","endpoints":[
{"name":"DeepInfra | meta-llama/llama-3.3-70b-instruct-20241206","model_id":"meta-llama/llama-3.3-70b-instruct","provider_name":"DeepInfra","tag":"deepinfra/us-east/blue/turbo","quantization":"fp8","service_tier":"priority","pricing":{"prompt":"0.0000006","completion":"0.0000012"}},
{"name":"DeepInfra | meta-llama/llama-3.3-70b-instruct-20241206","model_id":"meta-llama/llama-3.3-70b-instruct","provider_name":"DeepInfra","tag":"deepinfra/us-east/blue","quantization":"fp8","service_tier":null,"pricing":{"prompt":"0.0000003","completion":"0.0000006"}}
]}}`
	lookup := func(t *testing.T, data string) (publicTierRates, []string) {
		t.Helper()
		client := publicTierFixture(t, map[string]string{openRouterTierModelsURL + "/" + model + "/endpoints": data})
		rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{model})
		require.NoError(t, err)
		return rates[model], warnings
	}
	for _, suffix := range []string{"priority", "fast", "turbo", "prime", "highspeed"} {
		t.Run(suffix, func(t *testing.T) {
			data := strings.Replace(fixture, "/turbo", "/"+suffix, 1)
			rates, warnings := lookup(t, data)
			require.Empty(t, warnings)
			double := ratio_setting.UniformServiceTierRate(2)
			require.Equal(t, publicTierRates{"fast": double, "priority": double}, rates)
		})
	}
	for _, tc := range []struct{ name, from, to string }{
		{"different tier", `"priority"`, `"flex"`},
		{"no tier", `"priority"`, `null`},
		{"different region", "us-east", "us-west"},
		{"different deployment", "blue", "green"},
		{"different snapshot", "20241206", "20241207"},
		{"different quantization", "fp8", "bf16"},
		{"different provider", `"provider_name":"DeepInfra"`, `"provider_name":"Other"`},
		{"different model variant", `"model_id":"` + model + `"`, `"model_id":"` + model + `:batch"`},
		{"not a terminal segment", "/turbo", "/turbo/us-east"},
		{"not an exact segment", "/turbo", "/turbo-v2"},
		{"multiple suffixes", "/turbo", "/prime/turbo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rates, warnings := lookup(t, strings.Replace(fixture, tc.from, tc.to, 1))
			require.Empty(t, rates)
			require.Len(t, warnings, 1)
		})
	}
}

func TestPublicTierOpenRouterVariantIndex(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL: `{"data":[{"id":"anthropic/claude-opus-5.5:batch","canonical_slug":"anthropic/claude-opus-5.5"}]}`,
	})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{"claude-opus-5-5", "claude-opus-5.5"})
	require.NoError(t, err)
	require.Empty(t, rates)
	require.Len(t, warnings, 2)
	for _, warning := range warnings {
		require.Contains(t, warning, "no exact OpenRouter model ID")
	}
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

func TestPublicTierOpenRouterEndpointFailure(t *testing.T) {
	client := publicTierFixture(t, map[string]string{
		openRouterTierModelsURL + "/openai/gpt-5.5/endpoints": openRouterTierFixture,
	})
	transport := client.Transport
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == openRouterTierModelsURL+"/a/unavailable/endpoints" {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
		}
		return transport.RoundTrip(r)
	})
	rates, warnings, err := fetchPublicTierRates(t.Context(), client, "openrouter", []string{"a/unavailable", "openai/gpt-5.5"})
	require.NoError(t, err)
	require.Len(t, rates, 1)
	require.Equal(t, ratio_setting.UniformServiceTierRate(2.5), rates["openai/gpt-5.5"]["priority"])
	require.Equal(t, []string{"a/unavailable: OpenRouter endpoints: HTTP 503"}, warnings)

	rates, warnings, err = fetchPublicTierRates(t.Context(), client, "openrouter", []string{"a/unavailable"})
	require.ErrorContains(t, err, "HTTP 503")
	require.Empty(t, rates)
	require.Len(t, warnings, 1)
}

func TestPublicTierOpenRouterBatchDeadline(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	client := *publicTierClient
	var calls atomic.Int32
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 5 {
			cancel(errTierFetchTimeout)
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.String(), openRouterTierModelsURL+"/"), "/endpoints")
		body := strings.ReplaceAll(openRouterTierFixture, "openai/gpt-5.5", id)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	models := []string{"a/one", "a/two", "a/three", "a/four", "a/five", "a/six"}
	rates, warnings, err := fetchPublicTierRates(ctx, &client, "openrouter", models)
	require.NoError(t, err)
	require.NotEmpty(t, rates)
	require.NotEmpty(t, warnings)
	require.Equal(t, len(models), len(rates)+len(warnings))
}

func TestPublicTierOpenRouterCancelQueuedRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := *publicTierClient
	require.Equal(t, 15*time.Second, client.Timeout)
	var calls atomic.Int32
	client.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 4 {
			cancel()
		}
		<-r.Context().Done()
		// NOTE: A transport can still finish a successful read after cancellation.
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.String(), openRouterTierModelsURL+"/"), "/endpoints")
		body := strings.ReplaceAll(openRouterTierFixture, "openai/gpt-5.5", id)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	models := []string{"a/one", "a/two", "a/three", "a/four", "a/five", "a/six"}
	rates, warnings, err := fetchPublicTierRates(ctx, &client, "openrouter", models)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, rates)
	require.Nil(t, warnings)
	require.EqualValues(t, 4, calls.Load())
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
