package model

import (
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupRetentionLogDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	old := LOG_DB
	LOG_DB = db
	t.Cleanup(func() {
		LOG_DB = old
		_ = sqlDB.Close()
	})
	require.NoError(t, db.AutoMigrate(&Log{}, &WarningLog{}))
}

func TestDeleteExpiredConsumeLogs(t *testing.T) {
	setupRetentionLogDB(t)
	logs := make([]Log, 1001)
	for i := range logs {
		logs[i] = Log{Type: LogTypeConsume, CreatedAt: 99}
	}
	for _, ts := range []int64{100, 199, 200, 299, 300, 301} {
		logs = append(logs, Log{Type: LogTypeConsume, CreatedAt: ts})
	}
	protected := []int{LogTypeTopup, LogTypeManage, LogTypeSystem, LogTypeError, LogTypeRefund, 999}
	for _, kind := range protected {
		logs = append(logs, Log{Type: kind, CreatedAt: 201})
	}
	require.NoError(t, LOG_DB.CreateInBatches(logs, 20).Error)
	var batches []int64
	require.NoError(t, LOG_DB.Callback().Delete().After("gorm:delete").Register("track_batches", func(tx *gorm.DB) {
		batches = append(batches, tx.RowsAffected)
	}))
	deleted, err := DeleteExpiredConsumeLogs(t.Context(), 300, 100, 200)
	require.NoError(t, err)
	require.EqualValues(t, 1003, deleted)
	require.Equal(t, []int64{500, 500, 3}, batches)
	var remaining []int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("type = ?", LogTypeConsume).Order("created_at").Pluck("created_at", &remaining).Error)
	require.Equal(t, []int64{100, 199, 300, 301}, remaining)
	var kinds []int
	require.NoError(t, LOG_DB.Model(&Log{}).Where("type <> ?", LogTypeConsume).Pluck("type", &kinds).Error)
	require.ElementsMatch(t, protected, kinds)
	deleted, err = DeleteExpiredConsumeLogs(t.Context(), 300, 100, 200)
	require.NoError(t, err)
	require.Zero(t, deleted)
}

func TestDeleteExpiredWarningLogsRetry(t *testing.T) {
	setupRetentionLogDB(t)
	warnings := make([]WarningLog, 1002)
	for i := range warnings {
		warnings[i].CreatedAt = 99
	}
	warnings[1001].CreatedAt = 100
	require.NoError(t, LOG_DB.CreateInBatches(warnings, 20).Error)
	failure := errors.New("second batch failed")
	var attempts int
	require.NoError(t, LOG_DB.Callback().Delete().Before("gorm:delete").Register("fail_second_batch", func(tx *gorm.DB) {
		attempts++
		if attempts == 2 {
			tx.AddError(failure)
		}
	}))
	deleted, err := DeleteExpiredWarningLogs(t.Context(), 100)
	require.ErrorIs(t, err, failure)
	require.EqualValues(t, 500, deleted)
	deleted, err = DeleteExpiredWarningLogs(t.Context(), 100)
	require.NoError(t, err)
	require.EqualValues(t, 501, deleted)
	var remaining []int64
	require.NoError(t, LOG_DB.Model(&WarningLog{}).Pluck("created_at", &remaining).Error)
	require.Equal(t, []int64{100}, remaining)
}

func TestDeleteExpiredPoeLogsKeepsChannelCursors(t *testing.T) {
	setupRetentionLogDB(t)
	require.NoError(t, DB.AutoMigrate(&PoeLog{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM poe_logs") })
	log := Log{Type: LogTypeConsume, CreatedAt: 10}
	require.NoError(t, LOG_DB.Create(&log).Error)
	require.NoError(t, DB.Create(&[]PoeLog{
		{ChannelId: 1, QueryId: "linked", LogId: log.Id, CreationTime: 10_000_000},
		{ChannelId: 1, QueryId: "tie1", CreationTime: 20_000_000},
		{ChannelId: 1, QueryId: "tie2", CreationTime: 20_000_000},
		{ChannelId: 2, QueryId: "only", CreationTime: 5_000_000},
		{ChannelId: 3, QueryId: "old", CreationTime: 99_999_999},
		{ChannelId: 3, QueryId: "cutoff", CreationTime: 100_000_000},
		{ChannelId: 3, QueryId: "recent", CreationTime: 101_000_000},
	}).Error)
	deleted, err := DeleteExpiredPoeLogs(t.Context(), 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)
	var ids []string
	require.NoError(t, DB.Model(&PoeLog{}).Pluck("query_id", &ids).Error)
	require.ElementsMatch(t, []string{"tie1", "tie2", "only", "cutoff", "recent"}, ids)
	require.NoError(t, LOG_DB.First(&Log{}, log.Id).Error)
}
