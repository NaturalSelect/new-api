package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenRouter, UpstreamModelName: fullID, UpstreamServiceTier: "priority"},
		PriceData:   types.PriceData{ModelRatio: 2}, ServiceTierRates: ratio_setting.CurrentServiceTierRates(),
	}
	require.NoError(t, runServiceTierSync(t.Context(), time.Now().Add(2*time.Hour)))
	require.Equal(t, 3.0, info.EffectiveModelRatio())
	info.ServiceTierRates = ratio_setting.CurrentServiceTierRates()
	require.Equal(t, 4.0, info.EffectiveModelRatio())
	info.RecordOpenAIServiceTier("fast")
	require.Equal(t, 6.0, info.EffectiveModelRatio())
	info.RecordOpenAIServiceTier("standard")
	require.Equal(t, 2.0, info.EffectiveModelRatio())
	state, err := GetServiceTierSync()
	require.NoError(t, err)
	require.Len(t, state.Rates, 1)
	require.Len(t, state.Rates[local], 1)
	require.Equal(t, 2.0, state.Rates[local]["priority"].Input)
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
