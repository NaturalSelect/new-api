package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

type realtimeHold struct {
	relaycommon.BillingSettler
	held    int
	targets []int
}

func (h *realtimeHold) GetPreConsumedQuota() int { return h.held }
func (h *realtimeHold) Reserve(target int) error {
	h.targets = append(h.targets, target)
	h.held = target
	return nil
}

func realtimeBillingInfo(t *testing.T) (*relaycommon.RelayInfo, *realtimeHold) {
	t.Helper()
	saved := ratio_setting.ServiceTierRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(saved)) })
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{"*":{"flex":0.5,"premium":3}}`))
	hold := &realtimeHold{held: 2}
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "realtime"},
		PriceData:   types.PriceData{ModelRatio: 2, CompletionRatio: 4, AudioRatio: 5, AudioCompletionRatio: 2, ImageRatio: 3, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.5}},
		Billing:     hold,
	}, hold
}

func TestRealtimeServiceTierWalletAndLog(t *testing.T) {
	truncate(t)
	const balance = 10000000
	seedUser(t, 1, balance)
	seedToken(t, 1, 1, "tier-test", balance)
	seedChannel(t, 1)
	ctx := newLogInfoContext(nil)
	info, _ := realtimeBillingInfo(t)
	info.Billing = nil
	info.StartTime = time.Now()
	info.FirstResponseTime = info.StartTime
	info.IsStream = true
	ctx.Request.URL.Path = "/v1/realtime"
	info.UserId, info.TokenId, info.ChannelId = 1, 1, 1
	info.TokenKey = "tier-test"
	info.OriginModelName = "local"
	info.UsingGroup = "default"
	info.ForcePreConsume = true
	info.UserSetting.BillingPreference = "wallet_only"
	require.Nil(t, PreConsumeBilling(ctx, 6, info))
	var bill RealtimeBilling
	for _, tier := range []string{"premium", "default"} {
		info.RecordOpenAIServiceTier(tier)
		require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{InputTokens: 10}, "premium"))
	}
	require.Equal(t, 40, info.Billing.GetPreConsumedQuota())
	require.Equal(t, balance-40, getUserQuota(t, 1))
	PostWssConsumeQuota(ctx, info, info.OriginModelName, &bill, "")
	require.Equal(t, balance-40, getUserQuota(t, 1))
	require.Equal(t, balance-40, getTokenRemainQuota(t, 1))
	require.EqualValues(t, 1, countLogs(t))
	log := getLastLog(t)
	require.Equal(t, 40, log.Quota)
	require.Equal(t, 20, log.PromptTokens)
	require.Equal(t, info.OriginModelName, log.ModelName)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	require.Equal(t, "premium", other["requested_service_tier"])
	require.Equal(t, true, other["service_tier_mixed"])
	calculation := other["billing_calculation"].(map[string]any)
	require.Equal(t, float64(log.Quota), calculation["unrounded_quota"])
	parts := calculation["parts"].([]any)
	require.Len(t, parts, 2)
	require.Equal(t, "premium", parts[1].(map[string]any)["service_tier"])
	require.NotContains(t, other, "service_tier_ratio")
}

func TestRealtimeBillingCumulativeReserveAndSettlement(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	var bill RealtimeBilling
	charge := func(tier string, n int) {
		info.RecordOpenAIServiceTier(tier)
		require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{
			InputTokens: n, TotalTokens: n, InputTokenDetails: dto.InputTokenDetails{TextTokens: n},
		}, tier))
	}
	charge("flex", 1)
	charge("premium", 3)
	charge("flex", 1) // NOTE: Two half units on one tier only round once.
	charge("default", 5)
	charge("premium", 0)
	require.Equal(t, []int{10, 15}, hold.targets)
	info.RecordOpenAIServiceTier("flex")
	quota, _ := bill.finalQuota(info)
	require.Equal(t, 15, quota)
	require.Equal(t, hold.held, quota)
	require.Equal(t, 10, bill.InputTokens)
	require.Equal(t, 2, bill.tiers["flex"].InputTokenDetails.TextTokens)
	other := map[string]any{"model_ratio": 1.0, "service_tier_ratio": 0.5, "service_tier_ratios": map[string]float64{"input": 3}}
	bill.applyLogTier(other)
	require.Equal(t, "mixed", other["service_tier"])
	require.Equal(t, true, other["service_tier_mixed"])
	require.NotContains(t, other, "service_tier_ratio")
	require.NotContains(t, other, "model_ratio")
	require.NotContains(t, other, "service_tier_ratios")
}

func TestRealtimeBillingSingleTierSurvivesIdleSwitch(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	var bill RealtimeBilling
	info.RecordOpenAIServiceTier("flex")
	usage := &dto.RealtimeUsage{
		InputTokens: 12, OutputTokens: 8, TotalTokens: 20,
		InputTokenDetails:  dto.InputTokenDetails{TextTokens: 10, AudioTokens: 2, CachedTokens: 4},
		OutputTokenDetails: dto.OutputTokenDetails{TextTokens: 5, AudioTokens: 3},
	}
	require.NoError(t, bill.Consume(info, usage, "fast"))
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{}`))
	info.RecordOpenAIServiceTier("premium")
	quota, _ := bill.finalQuota(info)
	want, _ := calculateAudioQuota(info.PriceData, relaycommon.TokenPricing{Speed: 1, Tier: ratio_setting.UniformServiceTierRate(0.5)}, usage.InputTokenDetails, usage.OutputTokenDetails)
	require.Equal(t, want, quota)
	require.Equal(t, []int{quota}, hold.targets)
	require.Equal(t, *usage, bill.RealtimeUsage)
	other := GenerateWssOtherInfo(newLogInfoContext(nil), info, &bill.RealtimeUsage, info.EffectiveModelRatio(), 0.5, 1, 1, 1, 0, -1)
	bill.applyLogTier(other)
	require.Equal(t, "fast", other["requested_service_tier"])
	require.Equal(t, "flex", other["service_tier"])
	require.Equal(t, 0.5, other["service_tier_ratio"])
	require.Equal(t, 1.0, other["model_ratio"])
}

func TestRealtimeUniformServiceTierCacheBilling(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	info.PriceData.CacheRatio = 0.25
	info.PriceData.CacheCreationRatio = 2
	info.RecordOpenAIServiceTier("premium")
	var bill RealtimeBilling
	usage := &dto.RealtimeUsage{InputTokens: 20, TotalTokens: 20, InputTokenDetails: dto.InputTokenDetails{TextTokens: 20, CachedTokens: 12, CachedCreationTokens: 2}}
	require.NoError(t, bill.Consume(info, usage, "premium"))
	require.Equal(t, (6+3+4)*3, hold.held)
	other := GenerateWssOtherInfo(newLogInfoContext(nil), info, usage, info.EffectiveModelRatio(), 0.5, 1, 1, 1, 0, -1)
	require.Equal(t, 6, other["text_input"])
	require.Equal(t, 12, other["cache_tokens"])
	require.Equal(t, 0.25, other["cache_ratio"])
	require.Equal(t, 2, other["cache_creation_tokens"])
	require.Equal(t, 3.0, other["service_tier_ratio"])
}

func TestRealtimeServiceTierCacheAcrossTurns(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	info.PriceData.CacheRatio = 0.5
	info.RecordOpenAIServiceTier("premium")
	var bill RealtimeBilling
	first := &dto.RealtimeUsage{InputTokens: 10, InputTokenDetails: dto.InputTokenDetails{AudioTokens: 10, CachedTokens: 6}}
	require.NoError(t, bill.Consume(info, first, "premium"))
	require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{InputTokens: 10, OutputTokens: 2}, "premium"))
	require.Nil(t, first.InputTokenDetails.CachedTokensDetails)
	require.Equal(t, (4*5+6/2+10+2*4)*3, hold.held)
}

func TestRealtimeServiceTierPartialDetails(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	info.RecordOpenAIServiceTier("premium")
	info.PriceData.CacheRatio = 0.5
	var bill RealtimeBilling
	usage := dto.RealtimeUsage{InputTokens: 20, OutputTokens: 5, InputTokenDetails: dto.InputTokenDetails{
		AudioTokens: 8, CachedTokens: 6, CachedTokensDetails: &dto.CachedTokensDetails{TextTokens: 2, AudioTokens: 4},
	}}
	require.NoError(t, bill.Consume(info, &usage, "premium"))
	require.Zero(t, usage.InputTokenDetails.TextTokens)
	require.Equal(t, 25, bill.TotalTokens)
	in := splitAudioInputs(bill.InputTokenDetails)
	require.Equal(t, 10, in.TextTokens)
	require.Equal(t, 4, in.AudioTokens)
	price := info.PriceData
	require.Equal(t, int(3*(10+4*price.AudioRatio+3+5*price.CompletionRatio)), hold.held)
	info.RecordOpenAIServiceTier("flex")
	require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{InputTokens: 5}, "flex"))
	bill.finalQuota(info)
	other := GenerateWssOtherInfo(newLogInfoContext(nil), info, &bill.RealtimeUsage, 2, 0.5, 1, 1, 1, 0, -1)
	bill.applyLogTier(other)
	require.NotContains(t, other, "cache_ratio")
	require.NotContains(t, other, "completion_ratio")
	require.Equal(t, 6, other["cache_tokens"])
}

func TestRealtimeBillingSplitServiceTier(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	rates, err := ratio_setting.ParseServiceTierRates(`{"realtime":{"burst":{"input":3,"output":4,"cache_read":2,"cache_write":5}}}`)
	require.NoError(t, err)
	info.ServiceTierRates = rates
	info.PriceData.CacheRatio = 0.5
	info.PriceData.CacheCreationRatio = 2
	info.RecordOpenAIServiceTier("burst")
	var bill RealtimeBilling
	usage := &dto.RealtimeUsage{InputTokens: 12, OutputTokens: 8, TotalTokens: 20,
		InputTokenDetails:  dto.InputTokenDetails{TextTokens: 10, AudioTokens: 2, CachedTokens: 4, CachedCreationTokens: 1},
		OutputTokenDetails: dto.OutputTokenDetails{TextTokens: 5, AudioTokens: 3}}
	require.NoError(t, bill.Consume(info, usage, "burst"))
	base := info.PriceData
	want := int((5+2*base.AudioRatio)*3 + 4 + 10 + (5*base.CompletionRatio+3*base.AudioRatio*base.AudioCompletionRatio)*4)
	require.Equal(t, want, hold.held)
	price := info.TokenPricing().Effective(base)
	log := GenerateWssOtherInfo(newLogInfoContext(nil), info, usage, price.ModelRatio, 0.5, price.CompletionRatio, price.AudioRatio, price.AudioCompletionRatio, 0, -1)
	require.Equal(t, 5, log["text_input"])
	require.Equal(t, 4, log["cache_tokens"])
	require.Equal(t, 1, log["cache_creation_tokens"])
	require.InDelta(t, 1.0/3, log["cache_ratio"], 1e-12)
	require.InDelta(t, 10.0/3, log["cache_creation_ratio"], 1e-12)
	info.RecordOpenAIServiceTier("default")
	require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{TotalTokens: 5, InputTokenDetails: dto.InputTokenDetails{TextTokens: 5}}, "default"))
	quota, _ := bill.finalQuota(info)
	require.Equal(t, want+5, quota)
}

func TestRealtimeServiceTierExpressionCachedAudio(t *testing.T) {
	for _, tc := range []struct {
		cost string
		want int
	}{
		{`p + ai * 5 + cr * 0.5`, 10 + 4*5 + 3},
		{`p + ai * 5`, 12 + 8*5},
		{`p + cr * 0.5`, 14 + 3},
	} {
		t.Run(tc.cost, func(t *testing.T) {
			info, _ := realtimeBillingInfo(t)
			expr := `param("service_tier") == "premium" ? tier("premium", ` + tc.cost + `) : tier("base", p)`
			info.TieredBillingSnapshot = makeSnapshot(expr, 1, 20, 0)
			info.TieredBillingSnapshot.QuotaPerUnit = 1_000_000
			info.RecordOpenAIServiceTier("premium")
			var bill RealtimeBilling
			usage := &dto.RealtimeUsage{InputTokens: 20, InputTokenDetails: dto.InputTokenDetails{
				AudioTokens: 8, CachedTokens: 6, CachedTokensDetails: &dto.CachedTokensDetails{TextTokens: 2, AudioTokens: 4},
			}}
			require.NoError(t, bill.Consume(info, usage, "premium"))
			quota, _ := bill.finalQuota(info)
			require.Equal(t, tc.want, quota)
		})
	}
}

func TestRealtimeBillingExpressionUsesActualTiers(t *testing.T) {
	info, hold := realtimeBillingInfo(t)
	const expr = `param("service_tier") == "premium" ? tier("high", p * 4 + ai * 6) : tier("base", p + ai)`
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
		GroupRatio: 1, QuotaPerUnit: 1_000_000,
	}
	var bill RealtimeBilling
	for _, name := range []string{"premium", "flex"} {
		info.RecordOpenAIServiceTier(name)
		require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{
			InputTokens: 10, TotalTokens: 10, InputTokenDetails: dto.InputTokenDetails{TextTokens: 8, AudioTokens: 2},
		}, name))
	}
	quota, result := bill.finalQuota(info)
	require.Equal(t, 8*4+2*6+10, quota)
	require.Equal(t, "mixed", result.MatchedTier)
	require.Empty(t, info.UpstreamServiceTier)
	require.Empty(t, hold.targets)
}

func TestRealtimeBillingIndependentPricing(t *testing.T) {
	for _, mode := range []string{"per_call", "tiered_expr"} {
		t.Run(mode, func(t *testing.T) {
			info, hold := realtimeBillingInfo(t)
			info.PriceData.ModelPrice = 1
			info.PriceData.UsePrice = mode == "per_call"
			want := info.PriceData.GroupRatioInfo.PerCallQuota(1)
			if mode == "tiered_expr" {
				const expr = `len > 10 ? tier("all", p * 2 + c + 5) : tier("short", p)`
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
					BillingMode: mode, ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
					GroupRatio: 1, QuotaPerUnit: 1_000_000,
				}
				want = 22*3 + 22/2 + 5
			}
			var bill RealtimeBilling
			for _, tier := range []string{"premium", "flex"} {
				info.RecordOpenAIServiceTier(tier)
				require.NoError(t, bill.Consume(info, &dto.RealtimeUsage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12}, tier))
			}
			quota, result := bill.finalQuota(info)
			require.Equal(t, want, quota)
			if mode == "tiered_expr" {
				require.Equal(t, "all", result.MatchedTier)
				require.Nil(t, result.AppliedRates)
				require.Len(t, result.Parts, 2)
				require.Equal(t, 0.5, result.Parts[0].Terms[0].Ratio)
				require.Equal(t, 3.0, result.Parts[1].Terms[0].Ratio)
			}
			require.Empty(t, hold.targets)
		})
	}
}
