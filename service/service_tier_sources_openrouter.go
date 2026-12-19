package service

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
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
		if strings.HasPrefix(id, "anthropic/claude-") {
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
	var group errgroup.Group
	group.SetLimit(4)
	for id, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error {
			data, err := readTierData(ctx, client, openRouterTierModelsURL+"/"+id+"/endpoints", 2<<20)
			if err == nil {
				job.tables, err = parseOpenRouterTierPrices(id, data)
			}
			job.err = err
			return err
		})
	}
	firstErr := group.Wait()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	rates := make(map[string]publicTierRates)
	for _, job := range jobs {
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
		Input   string `json:"prompt"`
		Output  string `json:"completion"`
		Read    string `json:"input_cache_read"`
		Write   string `json:"input_cache_write"`
		Write1h string `json:"input_cache_write_1h"`
	} `json:"pricing"`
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
	groups := make(map[deployment]publicTierTable)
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
		// NOTE: The endpoint name includes the deployment snapshot; tags can also identify regions.
		tag := strings.TrimSuffix(endpoint.Tag, "/"+tier)
		if tag == endpoint.Tag {
			switch tier {
			case "priority":
				tag = strings.TrimSuffix(tag, "/fast")
			case "fast":
				tag = strings.TrimSuffix(tag, "/priority")
			case "standard":
				tag = strings.TrimSuffix(tag, "/default")
			}
		}
		key := deployment{endpoint.Provider, endpoint.Name, tag, endpoint.Quantization}
		if groups[key] == nil {
			groups[key] = make(publicTierTable)
		}
		price := endpoint.Pricing
		groups[key].add(tier, publicTierPrices{
			input: tierPrice(price.Input), output: tierPrice(price.Output),
			read: tierPrice(price.Read), write: tierPrice(price.Write), longWrite: tierPrice(price.Write1h),
		})
	}
	return slices.Collect(maps.Values(groups)), nil
}
