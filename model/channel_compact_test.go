package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestCompactRoutingRequiresSupportedAPIAndSetting(t *testing.T) {
	channel := &Channel{Type: constant.ChannelTypeOpenAI, Models: "gpt,gpt-openai-compact"}
	for _, raw := range []string{`{}`, `{"responses_compact_enabled":false}`, `{"responses_compact_enabled":true,"proxy":1}`} {
		channel.Setting = &raw
		require.Equal(t, []string{"gpt"}, channel.GetRoutableModels())
		require.Equal(t, raw, *channel.Setting)
	}
	channel.SetSetting(dto.ChannelSettings{ResponsesCompactEnabled: true})
	for _, channelType := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeCodex, constant.ChannelTypeAzure} {
		channel.Type = channelType
		require.Equal(t, channel.GetModels(), channel.GetRoutableModels())
	}
	channel.Type = constant.ChannelTypeAnthropic
	require.Equal(t, []string{"gpt"}, channel.GetRoutableModels())
}

func TestCompactRoutingAndRetry(t *testing.T) {
	truncateTables(t)
	previousCache, previousGroups, previousChannels := common.MemoryCacheEnabled, group2model2channels, channelsIDM
	t.Cleanup(func() {
		common.MemoryCacheEnabled, group2model2channels, channelsIDM = previousCache, previousGroups, previousChannels
	})
	const compact = "gpt-openai-compact"
	const models = "gpt," + compact + ",gpt-4-gizmo-*"
	high := insertBatchEditChannel(t, "high", models, "default")
	low := insertBatchEditChannel(t, "low", models, "default")
	low.Priority = common.GetPointer(int64(1))
	low.SetSetting(dto.ChannelSettings{ResponsesCompactEnabled: true, Proxy: "test"})
	require.NoError(t, low.Update())
	for _, cache := range []bool{false, true} {
		common.MemoryCacheEnabled = cache
		InitChannelCache()
		require.False(t, IsChannelEnabledForGroupModel("default", compact, high.Id))
		require.True(t, IsChannelEnabledForGroupModel("default", compact, low.Id))
		for retry := range 3 {
			channel, err := GetRandomSatisfiedChannel("default", compact, retry)
			require.NoError(t, err)
			require.NotNil(t, channel)
			require.Equal(t, low.Id, channel.Id)
		}
		ordinary, err := GetRandomSatisfiedChannel("default", "gpt", 0)
		require.NoError(t, err)
		require.NotNil(t, ordinary)
		require.Equal(t, high.Id, ordinary.Id)
		const gizmo = "gpt-4-gizmo-abc-openai-compact"
		require.False(t, IsChannelEnabledForGroupModel("default", gizmo, low.Id))
		missing, err := GetRandomSatisfiedChannel("default", gizmo, 0)
		require.NoError(t, err)
		require.Nil(t, missing)
	}

	_, err := BatchEditChannels([]int{low.Id}, ChannelBatchEditParams{ThinkingToContent: boolPtr(true)})
	require.NoError(t, err)
	require.True(t, reloadChannel(t, low.Id).AllowsResponsesCompact())
	for _, enabled := range []bool{false, true} {
		_, err := BatchEditChannels([]int{low.Id}, ChannelBatchEditParams{ResponsesCompactEnabled: &enabled})
		require.NoError(t, err)
		updated := reloadChannel(t, low.Id)
		require.Equal(t, models, updated.Models)
		require.Equal(t, "test", updated.GetSetting().Proxy)
		require.NoError(t, UpdateAbilityStatus(low.Id, true))
		for _, cache := range []bool{false, true} {
			common.MemoryCacheEnabled = cache
			InitChannelCache()
			require.Equal(t, enabled, IsChannelEnabledForGroupModel("default", compact, low.Id))
		}
	}
}

func TestMigrateResponsesCompactAbilities(t *testing.T) {
	truncateTables(t)
	const compact = "gpt-openai-compact"
	channel := insertBatchEditChannel(t, "legacy", "gpt,"+compact, "default")
	require.NoError(t, DB.Create(&Ability{ChannelId: channel.Id, Group: "default", Model: compact, Enabled: true}).Error)
	require.NoError(t, migrateResponsesCompactAbilities())
	require.Zero(t, countAbilities(t, channel.Id, "default", compact))
	require.EqualValues(t, 1, countAbilities(t, channel.Id, "default", "gpt"))
	require.Equal(t, channel.Models, reloadChannel(t, channel.Id).Models)
	channel.SetSetting(dto.ChannelSettings{ResponsesCompactEnabled: true})
	require.NoError(t, channel.Update())
	require.NoError(t, migrateResponsesCompactAbilities())
	require.EqualValues(t, 1, countAbilities(t, channel.Id, "default", compact))
}
