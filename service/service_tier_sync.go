package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const maxTierSyncModels = 50

var errTierFetchTimeout = errors.New("service tier fetch timeout")

type ServiceTierSource struct {
	Source    string `json:"source"`
	ChannelID int    `json:"channel_id,omitempty"`
}

type ServiceTierPreviewRequest struct {
	ServiceTierSource
	Models []string `json:"models"`
}

type ServiceTierPair struct {
	Model string `json:"model"`
	Tier  string `json:"tier"`
}

type serviceTierPreviewRow struct {
	ServiceTierPair
	Local    *ratio_setting.ServiceTierRate `json:"local"`
	Upstream ratio_setting.ServiceTierRate  `json:"upstream"`
	Manual   bool                           `json:"manual"`
}

type ServiceTierPreview struct {
	Rows     []serviceTierPreviewRow `json:"rows"`
	Warnings []string                `json:"warnings"`
}

func (pair *ServiceTierPair) normalize() error {
	name, err := ratio_setting.ExactTierModel(pair.Model)
	if err != nil {
		return err
	}
	pair.Model = name
	pair.Tier = ratio_setting.NormalizeServiceTier(pair.Tier)
	if pair.Tier == "" {
		return errors.New("invalid service tier name")
	}
	return nil
}

func (source ServiceTierSource) validate() error {
	switch source.Source {
	case "openrouter", "openai":
		if source.ChannelID != 0 {
			return errors.New("public prices do not use a channel")
		}
	case "newapi":
		if source.ChannelID <= 0 {
			return errors.New("select a New API channel")
		}
	default:
		return errors.New("unknown service tier price source")
	}
	return nil
}

func (source ServiceTierSource) fetch(ctx context.Context, models []string) (ratio_setting.ServiceTierRules, []string, error) {
	if err := source.validate(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, 60*time.Second, errTierFetchTimeout)
	defer cancel()
	if source.Source != "newapi" {
		return FetchPublicServiceTierRates(ctx, source.Source, models)
	}
	channel, err := model.GetChannelById(source.ChannelID, false)
	if err != nil {
		return nil, nil, err
	}
	base, err := url.Parse(channel.GetBaseURL())
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, nil, errors.New("invalid New API channel base URL")
	}
	client, err := NewProxyHttpClient(channel.GetSetting().Proxy)
	if err != nil {
		return nil, nil, errors.New("invalid New API channel proxy")
	}
	peer := *client
	peer.Timeout = 15 * time.Second
	peer.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	body, err := readTierData(ctx, &peer, base.JoinPath("api/ratio_config").String(), 10<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("New API ratio_config: %w", err)
	}
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Rates  json.RawMessage `json:"service_tier_ratio"`
			Layers json.RawMessage `json:"service_tier_ratio_layers"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &response); err != nil || !response.Success || (response.Data.Layers == nil && response.Data.Rates == nil) {
		return nil, nil, errors.New("New API did not expose service tier prices")
	}
	var table *ratio_setting.ServiceTierRates
	if response.Data.Layers != nil {
		table, err = ratio_setting.ParseServiceTierRatioLayers(response.Data.Layers)
	} else {
		table, err = ratio_setting.ParseServiceTierRates(string(response.Data.Rates))
	}
	if err != nil {
		return nil, nil, fmt.Errorf("New API service tier prices: %w", err)
	}
	rates := make(ratio_setting.ServiceTierRules)
	var warnings []string
	for _, name := range models {
		tiers := table.ConfiguredTiers(name)
		if len(tiers) == 0 {
			warnings = append(warnings, name+": no published service tier prices")
			continue
		}
		rates[name] = tiers
	}
	return rates, warnings, nil
}

func PreviewServiceTierSync(ctx context.Context, request ServiceTierPreviewRequest) (*ServiceTierPreview, error) {
	if len(request.Models) == 0 || len(request.Models) > maxTierSyncModels {
		return nil, fmt.Errorf("select 1 to %d models", maxTierSyncModels)
	}
	models := make([]string, 0, len(request.Models))
	for _, name := range request.Models {
		modelName, err := ratio_setting.ExactTierModel(name)
		if err != nil {
			return nil, err
		}
		models = append(models, modelName)
	}
	slices.Sort(models)
	rates, warnings, err := request.fetch(ctx, slices.Compact(models))
	if err != nil {
		return nil, err
	}
	preview := &ServiceTierPreview{Rows: []serviceTierPreviewRow{}, Warnings: append([]string{}, warnings...)}
	local := ratio_setting.CurrentServiceTierRates()
	for name, tiers := range rates {
		for tier, upstream := range tiers {
			rate, manual := local.ConfiguredRate(name, tier)
			row := serviceTierPreviewRow{ServiceTierPair: ServiceTierPair{Model: name, Tier: tier}, Upstream: upstream, Manual: manual}
			if rate.Input != 0 {
				row.Local = &rate
			}
			preview.Rows = append(preview.Rows, row)
		}
	}
	slices.SortFunc(preview.Rows, func(a, b serviceTierPreviewRow) int {
		return cmp.Or(cmp.Compare(a.Model, b.Model), cmp.Compare(a.Tier, b.Tier))
	})
	return preview, nil
}
