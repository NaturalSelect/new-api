package service

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/modelcatalog"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"golang.org/x/sync/errgroup"
)

func openRouterTierIndex(ctx context.Context, client *http.Client) (map[string]string, error) {
	data, err := readTierData(ctx, client, openRouterTierModelsURL, 16<<20)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := common.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	index := make(map[string]string)
	add := func(alias, id string) {
		if previous, seen := index[alias]; seen && previous != id {
			index[alias] = ""
			return
		}
		index[alias] = id
	}
	for _, entry := range list.Data {
		id := strings.ToLower(entry.ID)
		_, slug, ok := strings.Cut(id, "/")
		if !ok || !publicTierModel.MatchString(id) {
			continue
		}
		// NOTE: Only exact routable IDs count; canonical_slug can be shared by several variants.
		add(slug, id)
		if strings.HasPrefix(id, "anthropic/claude-") && !strings.Contains(slug, ":") {
			if local, ok := modelcatalog.SimplifyOpenRouterID(id); ok && local != slug {
				add(local, id)
			}
		}
	}
	if len(index) == 0 {
		return nil, fmt.Errorf("empty OpenRouter model index")
	}
	return index, nil
}

func fetchOpenRouterTierRates(ctx context.Context, client *http.Client, selected map[string]string) (map[string]publicTierRates, []string, error) {
	var index map[string]string
	var indexErr error
	for _, id := range selected {
		if !strings.Contains(id, "/") {
			index, indexErr = openRouterTierIndex(ctx, client)
			break
		}
	}
	type lookup struct {
		models []string
		tables []publicTierTable
		err    error
	}
	jobs := make(map[string]*lookup)
	var warnings []string
	for model, id := range selected {
		if !strings.Contains(id, "/") {
			resolved, found := index[id]
			switch {
			case indexErr != nil:
				warnings = append(warnings, fmt.Sprintf("%s: OpenRouter model index: %v", model, indexErr))
				continue
			case !found:
				warnings = append(warnings, model+": no exact OpenRouter model ID")
				continue
			case resolved == "":
				warnings = append(warnings, model+": ambiguous OpenRouter model; specify author/slug")
				continue
			}
			id = resolved
		}
		if jobs[id] == nil {
			jobs[id] = &lookup{}
		}
		jobs[id].models = append(jobs[id].models, model)
	}
	if len(jobs) == 0 && indexErr != nil {
		return nil, warnings, fmt.Errorf("OpenRouter model index: %w", indexErr)
	}
	// NOTE: One unavailable endpoint must not cancel other models.
	var group errgroup.Group
	group.SetLimit(4)
	for _, id := range slices.Sorted(maps.Keys(jobs)) {
		job := jobs[id]
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error {
			data, err := readTierData(ctx, client, openRouterTierModelsURL+"/"+id+"/endpoints", 2<<20)
			var tables []publicTierTable
			if err == nil {
				tables, err = parseOpenRouterTierPrices(id, data)
			}
			job.tables, job.err = tables, err
			return err
		})
	}
	firstErr := group.Wait()
	if ctx.Err() != nil && context.Cause(ctx) != errTierFetchTimeout {
		return nil, nil, ctx.Err()
	}
	rates := make(map[string]publicTierRates)
	for _, job := range jobs {
		if job.tables == nil && job.err == nil {
			job.err = ctx.Err()
		}
		if job.err == nil {
			firstErr = nil
		}
		for _, model := range job.models {
			if job.err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: OpenRouter endpoints: %v", model, job.err))
				continue
			}
			result, notes := resolvePublicTierRates(model, job.tables)
			warnings = append(warnings, notes...)
			if len(result) != 0 {
				rates[model] = result
			}
		}
	}
	if firstErr != nil {
		return nil, warnings, fmt.Errorf("OpenRouter endpoint requests failed: %w", firstErr)
	}
	return rates, warnings, nil
}

type openRouterTierEndpoint struct {
	Name         string `json:"name"`
	Model        string `json:"model_id"`
	Provider     string `json:"provider_name"`
	Tag          string `json:"tag"`
	Quantization string `json:"quantization"`
	Tier         string `json:"service_tier"`
	Pricing      struct {
		dto.OpenRouterPricing
		Overrides []struct {
			dto.OpenRouterPricing
			MinPromptTokens *int     `json:"min_prompt_tokens"`
			UTCStart        *int     `json:"utc_start"`
			UTCEnd          *int     `json:"utc_end"`
			UTCDays         []string `json:"utc_days"`
		} `json:"overrides"`
	} `json:"pricing"`
}

func (e *openRouterTierEndpoint) pricesAt(tokens int) publicTierPrices {
	p := e.Pricing.OpenRouterPricing
	// NOTE: Later matching rules override individual prices, not the entire row.
	for _, rule := range e.Pricing.Overrides {
		if rule.MinPromptTokens == nil || *rule.MinPromptTokens < 0 || rule.UTCStart != nil || rule.UTCEnd != nil || rule.UTCDays != nil {
			return publicTierPrices{conflicting: true}
		}
		if tokens >= *rule.MinPromptTokens {
			p.Prompt = cmp.Or(rule.Prompt, p.Prompt)
			p.Completion = cmp.Or(rule.Completion, p.Completion)
			p.InputCacheRead = cmp.Or(rule.InputCacheRead, p.InputCacheRead)
			p.InputCacheWrite = cmp.Or(rule.InputCacheWrite, p.InputCacheWrite)
			p.InputCacheWrite1h = cmp.Or(rule.InputCacheWrite1h, p.InputCacheWrite1h)
		}
	}
	return publicTierPrices{input: tierPrice(p.Prompt), output: tierPrice(p.Completion), read: tierPrice(p.InputCacheRead), write: tierPrice(p.InputCacheWrite), longWrite: tierPrice(p.InputCacheWrite1h)}
}

// NOTE: Removing more than the final tier label can mix deployments or regions.
func openRouterDeploymentTag(tag, tier string) string {
	i := strings.LastIndexByte(tag, '/')
	if i <= 0 {
		return tag
	}
	suffix := strings.ToLower(tag[i+1:])
	if suffix == tier || (tier == "standard" && suffix == "default") {
		return tag[:i]
	}
	if tier == "priority" || tier == "fast" {
		switch suffix {
		case "priority", "fast", "turbo", "prime", "highspeed":
			return tag[:i]
		}
	}
	return tag
}

func parseOpenRouterTierPrices(id string, data []byte) ([]publicTierTable, error) {
	var response struct {
		Data struct {
			ID        string                   `json:"id"`
			Endpoints []openRouterTierEndpoint `json:"endpoints"`
		} `json:"data"`
	}
	if err := common.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	if !strings.EqualFold(response.Data.ID, id) {
		return nil, fmt.Errorf("model ID mismatch: got %q", response.Data.ID)
	}
	type deployment struct{ provider, name, tag, quantization string }
	groups := make(map[deployment][]openRouterTierEndpoint)
	for _, endpoint := range response.Data.Endpoints {
		if endpoint.Provider == "" || (endpoint.Model != "" && !strings.EqualFold(endpoint.Model, id)) {
			continue
		}
		tier := ratio_setting.NormalizeServiceTier(endpoint.Tier)
		switch tier {
		case "":
			if endpoint.Tier != "" {
				continue
			}
			tier = "standard"
		case "default":
			tier = "standard"
		case "batch", "auto":
			continue
		}
		tag := openRouterDeploymentTag(endpoint.Tag, tier)
		key := deployment{endpoint.Provider, endpoint.Name, tag, endpoint.Quantization}
		endpoint.Tier = tier
		groups[key] = append(groups[key], endpoint)
	}
	var tables []publicTierTable
	for _, endpoints := range groups {
		limits := map[int]bool{0: true}
		for _, endpoint := range endpoints {
			for _, rule := range endpoint.Pricing.Overrides {
				if rule.MinPromptTokens != nil {
					limits[*rule.MinPromptTokens] = true
				}
			}
		}
		if len(limits) > 65 {
			return nil, fmt.Errorf("too many context price intervals for %s", id)
		}
		for tokens := range limits {
			table := make(publicTierTable)
			for _, endpoint := range endpoints {
				table.add(endpoint.Tier, endpoint.pricesAt(tokens))
			}
			tables = append(tables, table)
		}
	}
	return tables, nil
}
