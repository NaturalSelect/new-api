package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func int64Ptr(v int64) *int64 { return &v }
func uintPtr(v uint) *uint    { return &v }

func TestMigrateChannelConfig(t *testing.T) {
	truncateTables(t)

	source := &Channel{
		Name:               "source-ch",
		Key:                "sk-source-secret",
		Type:               14,
		Status:             2,
		OpenAIOrganization: nil,
		TestModel:          nil,
		Weight:             uintPtr(0),
		BaseURL:            nil,
		Other:              "",
		Models:             "claude-3-5-sonnet",
		Group:              "vip",
		ModelMapping:       nil,
		StatusCodeMapping:  nil,
		Priority:           int64Ptr(0),
		AutoBan:            intPtr(0),
		AutoBanOptimistic:  intPtr(0),
		AutoUnbanByBalance: intPtr(0),
		Tag:                nil,
		Setting:            nil,
		ParamOverride:      nil,
		HeaderOverride:     nil,
		Remark:             nil,
		OtherSettings:      "",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 1,
		},
	}
	require.NoError(t, DB.Create(source).Error)
	require.NoError(t, source.UpdateAbilities(nil))

	target := &Channel{
		Name:               "target-ch",
		Key:                "sk-target-key-1\nsk-target-key-2",
		Type:               1,
		Status:             1,
		CreatedTime:        1700000000,
		TestTime:           1700000100,
		ResponseTime:       250,
		Balance:            42.5,
		BalanceUpdatedTime: 1700000200,
		UsedQuota:          9999,
		OtherInfo:          `{"status_reason":"keep"}`,
		OpenAIOrganization: strPtr("org-old"),
		TestModel:          strPtr("gpt-4o"),
		Weight:             uintPtr(10),
		BaseURL:            strPtr("https://old.example.com"),
		Other:              `{"region":"us"}`,
		Models:             "gpt-4o,gpt-4o-mini",
		Group:              "default",
		ModelMapping:       strPtr(`{"a":"b"}`),
		StatusCodeMapping:  strPtr(`{"400":"500"}`),
		Priority:           int64Ptr(50),
		AutoBan:            intPtr(1),
		AutoBanOptimistic:  intPtr(1),
		AutoUnbanByBalance: intPtr(1),
		Tag:                strPtr("old-tag"),
		Setting:            strPtr(`{"proxy":"http://127.0.0.1:8080"}`),
		ParamOverride:      strPtr(`{"temperature":0.5}`),
		HeaderOverride:     strPtr(`{"X-Test":"1"}`),
		Remark:             strPtr("old remark"),
		OtherSettings:      `{"auto_cache_control":true}`,
		ChannelInfo: ChannelInfo{
			IsMultiKey:         true,
			MultiKeySize:       2,
			MultiKeyStatusList: map[int]int{1: 2},
		},
	}
	require.NoError(t, DB.Create(target).Error)
	require.NoError(t, target.UpdateAbilities(nil))

	updated, err := MigrateChannelConfig(MigrateChannelConfigParams{
		SourceChannelId: source.Id,
		TargetChannelId: target.Id,
		OverwriteName:   false,
		OverwriteStatus: false,
	})
	require.NoError(t, err)

	// Preserved identity, key, multi-key info, name, status, and runtime stats
	assert.Equal(t, target.Id, updated.Id)
	assert.Equal(t, "sk-target-key-1\nsk-target-key-2", updated.Key)
	assert.Equal(t, "target-ch", updated.Name)
	assert.Equal(t, 1, updated.Status)
	assert.Equal(t, int64(1700000000), updated.CreatedTime)
	assert.Equal(t, int64(1700000100), updated.TestTime)
	assert.Equal(t, 250, updated.ResponseTime)
	assert.Equal(t, 42.5, updated.Balance)
	assert.Equal(t, int64(1700000200), updated.BalanceUpdatedTime)
	assert.Equal(t, int64(9999), updated.UsedQuota)
	assert.Equal(t, `{"status_reason":"keep"}`, updated.OtherInfo)
	assert.True(t, updated.ChannelInfo.IsMultiKey)
	assert.Equal(t, 2, updated.ChannelInfo.MultiKeySize)
	assert.Equal(t, map[int]int{1: 2}, updated.ChannelInfo.MultiKeyStatusList)

	// Overwritten config fields, including zero/nil/empty values
	assert.Equal(t, 14, updated.Type)
	assert.Nil(t, updated.OpenAIOrganization)
	assert.Nil(t, updated.TestModel)
	require.NotNil(t, updated.Weight)
	assert.Equal(t, uint(0), *updated.Weight)
	require.NotNil(t, updated.BaseURL)
	assert.Equal(t, "", *updated.BaseURL)
	assert.Equal(t, "", updated.Other)
	assert.Equal(t, "claude-3-5-sonnet", updated.Models)
	assert.Equal(t, "vip", updated.Group)
	assert.Nil(t, updated.ModelMapping)
	require.NotNil(t, updated.StatusCodeMapping)
	assert.Equal(t, "", *updated.StatusCodeMapping)
	require.NotNil(t, updated.Priority)
	assert.Equal(t, int64(0), *updated.Priority)
	require.NotNil(t, updated.AutoBan)
	assert.Equal(t, 0, *updated.AutoBan)
	require.NotNil(t, updated.AutoBanOptimistic)
	assert.Equal(t, 0, *updated.AutoBanOptimistic)
	require.NotNil(t, updated.AutoUnbanByBalance)
	assert.Equal(t, 0, *updated.AutoUnbanByBalance)
	assert.Nil(t, updated.Tag)
	assert.Nil(t, updated.Setting)
	assert.Nil(t, updated.ParamOverride)
	assert.Nil(t, updated.HeaderOverride)
	assert.Nil(t, updated.Remark)
	assert.Equal(t, "", updated.OtherSettings)

	// Abilities synced to new group/model/status
	assert.Equal(t, int64(0), countAbilities(t, target.Id, "default", "gpt-4o"))
	assert.Equal(t, int64(1), countAbilities(t, target.Id, "vip", "claude-3-5-sonnet"))

	t.Run("overwrite name and status when requested", func(t *testing.T) {
		updated2, err := MigrateChannelConfig(MigrateChannelConfigParams{
			SourceChannelId: source.Id,
			TargetChannelId: target.Id,
			OverwriteName:   true,
			OverwriteStatus: true,
		})
		require.NoError(t, err)
		assert.Equal(t, "source-ch", updated2.Name)
		assert.Equal(t, 2, updated2.Status)
	})

	t.Run("reject same or missing channels", func(t *testing.T) {
		_, err := MigrateChannelConfig(MigrateChannelConfigParams{
			SourceChannelId: source.Id,
			TargetChannelId: source.Id,
		})
		assert.Error(t, err)

		_, err = MigrateChannelConfig(MigrateChannelConfigParams{
			SourceChannelId: source.Id,
			TargetChannelId: 999999,
		})
		assert.Error(t, err)
	})
}
