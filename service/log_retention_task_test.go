package service

import (
	"math"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupLogRetentionTask(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	oldDB, oldLogDB, oldOptions := model.DB, model.LOG_DB, common.OptionMap
	original := operation_setting.GetLogRetentionSetting()
	model.DB, model.LOG_DB, common.OptionMap = db, db, make(map[string]string)
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.OptionMap = oldDB, oldLogDB, oldOptions
		_ = sqlDB.Close()
	})
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Log{}, &model.WarningLog{}, &model.PoeLog{}, &model.TokenStatsCache{}, &model.QuotaData{}))
	t.Cleanup(func() {
		require.NoError(t, model.UpdateOption("log_retention_setting.consume_days", strconv.Itoa(original.ConsumeDays)))
		require.NoError(t, model.UpdateOption("log_retention_setting.warning_days", strconv.Itoa(original.WarningDays)))
		require.NoError(t, model.UpdateOption("log_retention_setting.poe_days", strconv.Itoa(original.PoeDays)))
	})
}

func TestLogRetentionProtectsPendingBackfill(t *testing.T) {
	setupLogRetentionTask(t)
	today := model.BucketTimestampToDay(common.GetTimestamp())
	oldest := tokenStatsBackfillHistoryStart(today)
	covered := model.BucketTimestampToDay(today - 10*86400)
	pending := model.BucketTimestampToDay(today - 20*86400)
	logs := []model.Log{
		{Type: model.LogTypeConsume, CreatedAt: oldest - 1},
		{Type: model.LogTypeConsume, CreatedAt: pending},
		{Type: model.LogTypeConsume, CreatedAt: covered},
		{Type: model.LogTypeConsume, CreatedAt: today},
	}
	require.NoError(t, model.LOG_DB.Create(&logs).Error)
	assertTimes := func(times ...int64) {
		t.Helper()
		var remaining []int64
		require.NoError(t, model.LOG_DB.Model(&model.Log{}).Order("created_at").Pluck("created_at", &remaining).Error)
		require.Equal(t, times, remaining)
	}
	runLogRetentionOnce()
	assertTimes(oldest-1, pending, covered, today)
	require.NoError(t, model.UpdateOption("log_retention_setting.consume_days", "7"))
	assertTimes(oldest-1, pending, covered, today)
	runLogRetentionOnce()
	assertTimes(pending, covered, today)
	for _, invalid := range []int64{0, -1, pending - 1} {
		require.NoError(t, model.AdvanceTokenStatsCacheWatermark(invalid))
		runLogRetentionOnce()
		assertTimes(pending, covered, today)
	}

	stats := model.TokenStatsCache{Day: covered, Count: 1, Quota: 42}
	quota := model.QuotaData{CreatedAt: covered, Count: 1, Quota: 42}
	require.NoError(t, model.LOG_DB.Create(&stats).Error)
	require.NoError(t, model.DB.Create(&quota).Error)
	require.NoError(t, model.AdvanceTokenStatsCacheWatermark(covered))
	runLogRetentionOnce()
	assertTimes(pending, today)
	require.Equal(t, covered, model.GetTokenStatsCacheWatermark())
	scanned, err := model.BackfillTokenStatsCacheDay(pending)
	require.NoError(t, err)
	require.EqualValues(t, 1, scanned)
	require.NoError(t, model.AdvanceTokenStatsCacheWatermark(model.BucketTimestampToDay(oldest-86400)))
	runLogRetentionOnce()
	assertTimes(today)
	var savedStats model.TokenStatsCache
	var savedQuota model.QuotaData
	require.NoError(t, model.LOG_DB.First(&savedStats, stats.Id).Error)
	require.NoError(t, model.DB.First(&savedQuota, quota.Id).Error)
	require.Equal(t, stats, savedStats)
	require.Equal(t, quota, savedQuota)
}

func TestLogRetentionIndependentPolicies(t *testing.T) {
	setupLogRetentionTask(t)
	old := common.GetTimestamp() - 10*86400
	require.NoError(t, model.LOG_DB.Create(&model.WarningLog{CreatedAt: old}).Error)
	require.NoError(t, model.DB.Create(&[]model.PoeLog{
		{ChannelId: 1, QueryId: "old", CreationTime: old * 1_000_000},
		{ChannelId: 1, QueryId: "cursor", CreationTime: (old + 1) * 1_000_000},
	}).Error)
	checkCounts := func(warnings, poe int64) {
		t.Helper()
		var count int64
		require.NoError(t, model.LOG_DB.Model(&model.WarningLog{}).Count(&count).Error)
		require.Equal(t, warnings, count)
		require.NoError(t, model.DB.Model(&model.PoeLog{}).Count(&count).Error)
		require.Equal(t, poe, count)
	}
	runLogRetentionOnce()
	checkCounts(1, 2)
	require.NoError(t, model.UpdateOption("log_retention_setting.warning_days", strconv.Itoa(math.MaxInt)))
	require.NoError(t, model.UpdateOption("log_retention_setting.poe_days", "30"))
	runLogRetentionOnce()
	checkCounts(1, 2)
	require.NoError(t, model.UpdateOption("log_retention_setting.consume_days", "7"))
	require.NoError(t, model.UpdateOption("log_retention_setting.warning_days", "7"))
	// NOTE: A missing consume table must not block the other cleanup policies.
	require.NoError(t, model.LOG_DB.Migrator().DropTable(&model.Log{}))
	runLogRetentionOnce()
	checkCounts(0, 2)
	require.NoError(t, model.UpdateOption("log_retention_setting.warning_days", "0"))
	require.NoError(t, model.UpdateOption("log_retention_setting.poe_days", "7"))
	require.NoError(t, model.LOG_DB.Create(&model.WarningLog{CreatedAt: old}).Error)
	runLogRetentionOnce()
	checkCounts(1, 1)
}
