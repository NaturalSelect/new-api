package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupServiceTierPeer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Option{}))
	base := server.URL + "/gateway/"
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "peer", BaseURL: &base, Key: "not-for-sync"}).Error)
	oldDB, oldOptions, manual := model.DB, common.OptionMap, ratio_setting.ServiceTierRatio2JSONString()
	model.DB, common.OptionMap = db, make(map[string]string)
	t.Cleanup(func() {
		model.DB, common.OptionMap = oldDB, oldOptions
		require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(manual))
		require.NoError(t, ratio_setting.UpdateServiceTierSyncByJSONString(`{"rates":{}}`))
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})
}

func TestServiceTierSyncOpenRouterClaude(t *testing.T) {
	setupServiceTierPeer(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected channel request") })
	previous := publicTierClient
	t.Cleanup(func() { publicTierClient = previous })
	publicTierClient = publicTierFixture(t, map[string]string{
		openRouterTierModelsURL: claudeTierIndex,
		openRouterTierModelsURL + "/anthropic/claude-opus-5.5/endpoints": claudeTierEndpoints,
	})
	const fullID = "anthropic/claude-opus-5.5"
	const local = "claude-opus-5-5"
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"claude-opus-*":{"fast":3}}`))
	preview, err := PreviewServiceTierSync(t.Context(), ServiceTierPreviewRequest{ServiceTierSource: ServiceTierSource{Source: "openrouter"}, Models: []string{fullID, local}})
	require.NoError(t, err)
	require.Len(t, preview.Rows, 4)
	for _, row := range preview.Rows {
		require.Equal(t, row.Tier == "fast", row.Manual)
		if row.Manual {
			require.Equal(t, 3.0, row.Local.Input)
		} else {
			require.Nil(t, row.Local)
		}
	}
	var update ServiceTierSyncUpdate
	require.NoError(t, common.UnmarshalJsonStr(`{"rates":{"claude-opus-5-5":{"priority":1.5}},"schedule":{"source":"openrouter","interval_hours":1,"pairs":[{"model":"claude-opus-5-5","tier":"priority"}]}}`, &update))
	_, err = ApplyServiceTierSync(update)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenRouter, UpstreamModelName: fullID, ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: true}},
		PriceData:   types.PriceData{ModelRatio: 2}, ServiceTierRates: ratio_setting.CurrentServiceTierRates(),
	}
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"priority"}`))
	require.NoError(t, runServiceTierSync(t.Context(), time.Now().Add(2*time.Hour)))
	require.Equal(t, 3.0, info.EffectiveModelRatio())
	info.ServiceTierRates = ratio_setting.CurrentServiceTierRates()
	require.Equal(t, 4.0, info.EffectiveModelRatio())
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"fast"}`))
	require.Equal(t, 6.0, info.EffectiveModelRatio())
	info.CaptureUpstreamPricingTier([]byte(`{"service_tier":"standard"}`))
	require.Equal(t, 2.0, info.EffectiveModelRatio())
	state, err := GetServiceTierSync()
	require.NoError(t, err)
	require.Len(t, state.Rates, 1)
	require.Len(t, state.Rates[local], 1)
	require.Equal(t, 2.0, state.Rates[local]["priority"].Input)
}

func applyLargeTierSchedule(t *testing.T, source ServiceTierSource, count int) []string {
	t.Helper()
	plan := ServiceTierSchedule{ServiceTierSource: source, IntervalHours: 1}
	rates := make(ratio_setting.ServiceTierRules)
	models := make([]string, count)
	for i := range models {
		name := fmt.Sprintf("gpt-mock-%03d", i)
		models[i] = name
		rates[name] = publicTierRates{"fast": ratio_setting.UniformServiceTierRate(1), "priority": ratio_setting.UniformServiceTierRate(3)}
		plan.Pairs = append(plan.Pairs, ServiceTierPair{Model: name, Tier: "fast"})
	}
	plan.Pairs = append(plan.Pairs, ServiceTierPair{Model: models[0], Tier: "priority"})
	slices.Reverse(plan.Pairs)
	raw, err := common.Marshal(plan)
	require.NoError(t, err)
	_, err = ApplyServiceTierSync(ServiceTierSyncUpdate{Rates: rates, Schedule: raw})
	require.NoError(t, err)
	return models
}

func setupBatchedOpenRouter(t *testing.T, count int) []string {
	t.Helper()
	setupServiceTierPeer(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected channel request") })
	models := applyLargeTierSchedule(t, ServiceTierSource{Source: "openrouter"}, count)
	responses := make(map[string]string)
	var index []map[string]string
	for _, name := range models {
		id := "openai/" + name
		index = append(index, map[string]string{"id": id})
		responses[openRouterTierModelsURL+"/"+id+"/endpoints"] = strings.ReplaceAll(openRouterTierFixture, "openai/gpt-5.5", id)
	}
	data, err := common.Marshal(map[string]any{"data": index})
	require.NoError(t, err)
	responses[openRouterTierModelsURL] = string(data)
	previous := publicTierClient
	t.Cleanup(func() { publicTierClient = previous })
	publicTierClient = publicTierFixture(t, responses)
	return models
}

func TestServiceTierSyncOpenRouterBatches(t *testing.T) {
	models := setupBatchedOpenRouter(t, 101)
	request := ServiceTierPreviewRequest{ServiceTierSource: ServiceTierSource{Source: "openrouter"}, Models: models[:51]}
	_, err := PreviewServiceTierSync(t.Context(), request)
	require.ErrorContains(t, err, "1 to 50")
	request.Models = models[:50]
	_, err = PreviewServiceTierSync(t.Context(), request)
	require.NoError(t, err)

	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"gpt-mock-001":{"fast":4}}`))
	var indexes, endpoints atomic.Int32
	transport := publicTierClient.Transport
	publicTierClient.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == openRouterTierModelsURL {
			if indexes.Add(1) == 2 {
				if endpoints.Load() != 50 {
					t.Errorf("second batch started after %d endpoint requests", endpoints.Load())
				}
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			}
		} else {
			endpoints.Add(1)
		}
		return transport.RoundTrip(r)
	})
	now := time.Now().Add(2 * time.Hour)
	err = runServiceTierSync(t.Context(), now)
	require.ErrorContains(t, err, "batch 2/3")
	require.ErrorContains(t, err, "HTTP 503")
	require.EqualValues(t, 3, indexes.Load())
	require.EqualValues(t, 51, endpoints.Load())
	state, err := GetServiceTierSync()
	require.NoError(t, err)
	for i, name := range models {
		want := 2.5
		if i == 1 || (i >= 50 && i < 100) {
			want = 1
		}
		require.Equal(t, want, state.Rates[name]["fast"].Input, name)
		if i != 0 {
			require.Equal(t, 3.0, state.Rates[name]["priority"].Input, name)
		}
	}
	require.Equal(t, 2.5, state.Rates[models[0]]["priority"].Input)
	require.NoError(t, runServiceTierSync(t.Context(), now.Add(time.Minute)))
	require.EqualValues(t, 3, indexes.Load())
}

func TestServiceTierSyncInterruptedBatches(t *testing.T) {
	for _, action := range []string{"edit", "disable", "cancel"} {
		t.Run(action, func(t *testing.T) {
			setupBatchedOpenRouter(t, 101)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var indexes atomic.Int32
			transport := publicTierClient.Transport
			previous := tierSyncRaw()
			publicTierClient.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == openRouterTierModelsURL && indexes.Add(1) == 2 {
					if action == "cancel" {
						cancel()
					} else {
						schedule := `null`
						if action == "edit" {
							schedule = `{"source":"openai","interval_hours":3,"pairs":[{"model":"gpt-mock-000","tier":"fast"}]}`
						}
						if _, err := ApplyServiceTierSync(ServiceTierSyncUpdate{Schedule: []byte(schedule)}); err != nil {
							return nil, err
						}
						previous = tierSyncRaw()
					}
				}
				return transport.RoundTrip(r)
			})
			err := runServiceTierSync(ctx, time.Now().Add(2*time.Hour))
			if action == "cancel" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.NoError(t, err)
			}
			require.EqualValues(t, 2, indexes.Load())
			require.Equal(t, previous, tierSyncRaw())
		})
	}
}

func TestServiceTierSyncLargeDocuments(t *testing.T) {
	for _, source := range []ServiceTierSource{{Source: "newapi", ChannelID: 1}, {Source: "openai"}} {
		t.Run(source.Source, func(t *testing.T) {
			var calls atomic.Int32
			setupServiceTierPeer(t, func(w http.ResponseWriter, r *http.Request) {
				if source.Source != "newapi" {
					t.Error("unexpected channel request")
				}
				calls.Add(1)
				io.WriteString(w, `{"success":true,"data":{"service_tier_ratio":{"*":{"fast":2}}}}`)
			})
			models := applyLargeTierSchedule(t, source, 51)
			var doc strings.Builder
			for i, tier := range []string{"Standard", "Fast"} {
				fmt.Fprintf(&doc, "### %s pricing data\n| Model | Input | Output | Cached input |\n", tier)
				for _, name := range models {
					fmt.Fprintf(&doc, "| %s | $%d | $%d | - |\n", name, i+1, i+1)
				}
			}
			previous := publicTierClient
			t.Cleanup(func() { publicTierClient = previous })
			publicTierClient = publicTierFixture(t, map[string]string{openAITierPricingURL: doc.String()})
			transport := publicTierClient.Transport
			publicTierClient.Transport = publicTierTransport(func(r *http.Request) (*http.Response, error) {
				if source.Source != "openai" {
					t.Error("unexpected public pricing request")
				}
				calls.Add(1)
				return transport.RoundTrip(r)
			})
			require.NoError(t, runServiceTierSync(t.Context(), time.Now().Add(2*time.Hour)))
			require.EqualValues(t, 1, calls.Load())
			state, err := GetServiceTierSync()
			require.NoError(t, err)
			for _, name := range models {
				require.Equal(t, 2.0, state.Rates[name]["fast"].Input, name)
			}
		})
	}
}

func TestServiceTierSyncPeerLayers(t *testing.T) {
	var response atomic.Value
	setupServiceTierPeer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gateway/api/ratio_config" {
			t.Errorf("unexpected peer path %s", r.URL.Path)
		}
		w.Write(response.Load().([]byte))
	})
	const snapshot = "gpt-5.4-2026-03-05"
	const alias = "openai/gpt-5.4-2026-03-05-high"
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"gpt-5.4-2026*":{"priority":3},"openai/gpt-5.4-2026*":{"priority":4}}`))
	require.NoError(t, ratio_setting.UpdateServiceTierSyncByJSONString(`{"rates":{"gpt-5.4":{"priority":2,"flex":{"input":0.5,"output":0.75}}}}`))
	peer := ratio_setting.CurrentServiceTierRates()
	require.Equal(t, 3.0, peer.ConfiguredTiers(snapshot)["priority"].Input)
	require.Equal(t, 4.0, peer.ConfiguredTiers(alias)["priority"].Input)
	data := ratio_setting.GetExposedData()

	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"gpt-*":{"priority":9}}`))
	require.NoError(t, ratio_setting.UpdateServiceTierSyncByJSONString(`{"rates":{"gpt-5.4":{"flex":8}}}`))
	local := ratio_setting.CurrentServiceTierRates()
	source := ServiceTierSource{Source: "newapi", ChannelID: 1}
	models := []string{snapshot, alias, "gpt-5.4"}
	fetch := func() ratio_setting.ServiceTierRules {
		t.Helper()
		body, err := common.Marshal(map[string]any{"success": true, "data": data})
		require.NoError(t, err)
		response.Store(body)
		rates, warnings, err := source.fetch(t.Context(), models)
		require.NoError(t, err)
		require.Empty(t, warnings)
		require.Same(t, local, ratio_setting.CurrentServiceTierRates())
		return rates
	}
	rates := fetch()
	for _, name := range models {
		require.Equal(t, peer.ConfiguredTiers(name), rates[name], name)
	}
	delete(data, "service_tier_ratio_layers")
	legacy := fetch()
	require.Equal(t, 2.0, legacy[snapshot]["priority"].Input)
	require.Equal(t, 0.75, legacy[snapshot]["flex"].Output)
	require.Equal(t, 9.0, local.ConfiguredTiers(snapshot)["priority"].Input)
	require.Equal(t, 8.0, local.ConfiguredTiers(snapshot)["flex"].Input)
}

func TestServiceTierSyncRejectsInvalidPeerLayers(t *testing.T) {
	var layers atomic.Value
	setupServiceTierPeer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"success":true,"data":{"service_tier_ratio":{"m":{"fast":2}},"service_tier_ratio_layers":%s}}`, layers.Load())
	})
	source := ServiceTierSource{Source: "newapi", ChannelID: 1}
	local := ratio_setting.CurrentServiceTierRates()
	for _, raw := range []string{
		`null`, `{"manual":{}}`, `{"synced":{}}`, `{"manual":{},"synced":null}`,
		`{"manual":{"m*bad":{"fast":3}},"synced":{}}`,
		`{"manual":{},"synced":{"m*":{"fast":3}}}`,
		`{"manual":{},"synced":{"m?":{"fast":3}}}`,
		`{"manual":{},"synced":{"m":{"fast":0}}}`,
		`{"manual":{},"synced":{"m":{"fast":{"input":2,"output":-1}}}}`,
		`{"manual":{},"synced":{"m":{"fast":3," FAST ":4}}}`,
	} {
		layers.Store(raw)
		_, _, err := source.fetch(t.Context(), []string{"m"})
		require.ErrorContains(t, err, "New API service tier prices:", raw)
		require.Same(t, local, ratio_setting.CurrentServiceTierRates())
	}
}

func TestServiceTierSyncPeerAndSchedule(t *testing.T) {
	var calls atomic.Int32
	setupServiceTierPeer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.String() != "/gateway/api/ratio_config" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected peer request")
		}
		if calls.Add(1) > 2 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"success":true,"data":{"model_ratio":{"m":2},"service_tier_ratio":{"*":{"fast":5,"burst":2},"m*":{"flex":0.8},"m":{"flex":{"input":0.5,"output":0.75}}}}}`)
	})
	var update ServiceTierSyncUpdate
	require.NoError(t, common.UnmarshalJsonStr(`{"rates":{"m":{"fast":2,"flex":1,"absent":3}},"schedule":{"source":"newapi","channel_id":1,"interval_hours":2,"pairs":[{"model":"m","tier":"fast"},{"model":"m","tier":"flex"},{"model":"m","tier":"absent"}]}}`, &update))
	state, err := ApplyServiceTierSync(update)
	require.NoError(t, err)
	state.Rates["m"]["flex"] = ratio_setting.UniformServiceTierRate(9)
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"*":{"fast":4}}`))
	preview, err := PreviewServiceTierSync(t.Context(), ServiceTierPreviewRequest{ServiceTierSource: state.Schedule.ServiceTierSource, Models: []string{"M", "m"}})
	require.NoError(t, err)
	require.NotNil(t, preview.Warnings)
	require.Empty(t, preview.Warnings)
	require.Len(t, preview.Rows, 3)
	require.Nil(t, preview.Rows[0].Local)
	require.Equal(t, "burst", preview.Rows[0].Tier)
	require.True(t, preview.Rows[1].Manual)
	require.Equal(t, 4.0, preview.Rows[1].Local.Input)
	require.Equal(t, 1.0, preview.Rows[2].Local.Input)
	require.Equal(t, 0.75, preview.Rows[2].Upstream.Output)
	start := time.Now()
	require.NoError(t, runServiceTierSync(t.Context(), start))
	require.EqualValues(t, 1, calls.Load())
	saved := tierSyncRaw()
	require.NoError(t, runServiceTierSync(t.Context(), start.Add(3*time.Hour)))
	require.Error(t, model.SaveServiceTierSync(saved, `{"rates":{}}`))
	after, err := GetServiceTierSync()
	require.NoError(t, err)
	require.Len(t, after.Rates["m"], 3)
	require.Equal(t, 2.0, after.Rates["m"]["fast"].Input)
	require.Equal(t, 3.0, after.Rates["m"]["absent"].Input)
	require.Equal(t, 0.75, after.Rates["m"]["flex"].Output)
	require.NotContains(t, after.Rates["m"], "burst")
	require.Error(t, runServiceTierSync(t.Context(), start.Add(6*time.Hour)))
	failed, err := GetServiceTierSync()
	require.NoError(t, err)
	require.Equal(t, after, failed)
	require.NoError(t, runServiceTierSync(t.Context(), start.Add(7*time.Hour)))
	require.EqualValues(t, 3, calls.Load())
}

func TestServiceTierSyncDisableDuringFetch(t *testing.T) {
	started, resume := make(chan struct{}), make(chan struct{})
	setupServiceTierPeer(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-resume:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `{"success":true,"data":{"service_tier_ratio":{"m":{"fast":9}}}}`)
	})
	var update ServiceTierSyncUpdate
	require.NoError(t, common.UnmarshalJsonStr(`{"rates":{"m":{"fast":2}},"schedule":{"source":"newapi","channel_id":1,"interval_hours":1,"pairs":[{"model":"m","tier":"fast"}]}}`, &update))
	_, err := ApplyServiceTierSync(update)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- runServiceTierSync(t.Context(), time.Now().Add(2*time.Hour)) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("fetch did not start: %v", err)
	}
	_, err = ApplyServiceTierSync(ServiceTierSyncUpdate{Schedule: []byte(`null`)})
	close(resume)
	require.NoError(t, err)
	require.NoError(t, <-done)
	state, err := GetServiceTierSync()
	require.NoError(t, err)
	require.Nil(t, state.Schedule)
	require.Equal(t, 2.0, state.Rates["m"]["fast"].Input)
}
