package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCleanupExpiredPlaygroundSessionsOnce(t *testing.T) {
	origDB := model.DB
	origTTL := operation_setting.GetPlaygroundSetting().SessionTTLDays
	origMax := operation_setting.GetPlaygroundSetting().MaxSessionsPerUser

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.PlaygroundSession{}))
	model.DB = db

	t.Cleanup(func() {
		model.DB = origDB
		operation_setting.GetPlaygroundSetting().SessionTTLDays = origTTL
		operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = origMax
	})

	now := time.Now()
	expiredMs := now.Add(-10 * 24 * time.Hour).UnixMilli()
	recentMs := now.Add(-2 * 24 * time.Hour).UnixMilli()

	for _, s := range []*model.PlaygroundSession{
		{
			UserId:          1,
			SessionId:       "old-unpinned",
			Title:           "Old unpinned",
			Pinned:          false,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"1"}]`,
			ClientCreatedAt: expiredMs,
			ClientUpdatedAt: expiredMs,
		},
		{
			UserId:          1,
			SessionId:       "old-pinned",
			Title:           "Old pinned",
			Pinned:          true,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"2"}]`,
			ClientCreatedAt: expiredMs,
			ClientUpdatedAt: expiredMs,
		},
		{
			UserId:          1,
			SessionId:       "recent-unpinned",
			Title:           "Recent",
			Pinned:          false,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"3"}]`,
			ClientCreatedAt: recentMs,
			ClientUpdatedAt: recentMs,
		},
	} {
		_, _, err := model.UpsertPlaygroundSession(s)
		require.NoError(t, err)
	}

	// TTL = 0 disables auto-reclamation.
	operation_setting.GetPlaygroundSetting().SessionTTLDays = 0
	reclaimed, err := CleanupExpiredPlaygroundSessionsOnce(context.Background())
	require.NoError(t, err)
	assert.Zero(t, reclaimed)

	_, err = model.GetPlaygroundSessionByID(1, "old-unpinned")
	require.NoError(t, err)

	// TTL = 7 days reclaims only old-unpinned, preserving old-pinned and recent-unpinned.
	operation_setting.GetPlaygroundSetting().SessionTTLDays = 7
	reclaimed, err = CleanupExpiredPlaygroundSessionsOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(1), reclaimed)

	_, err = model.GetPlaygroundSessionByID(1, "old-unpinned")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	_, err = model.GetPlaygroundSessionByID(1, "old-pinned")
	require.NoError(t, err)

	_, err = model.GetPlaygroundSessionByID(1, "recent-unpinned")
	require.NoError(t, err)
}
