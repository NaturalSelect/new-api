package model

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func cleanupPlaygroundSessions(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		DB.Exec("DELETE FROM playground_sessions")
		DB.Exec("DELETE FROM users")
	})
}

func TestPlaygroundSessionUpsertAndLastWriteWins(t *testing.T) {
	cleanupPlaygroundSessions(t)

	initial := &PlaygroundSession{
		UserId:          101,
		SessionId:       "sess-1",
		Title:           "First title",
		Pinned:          true,
		Model:           "gpt-5",
		MessageCount:    2,
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[{"id":"m1"},{"id":"m2"}]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	}

	applied, updatedAt, err := UpsertPlaygroundSession(initial)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, int64(2000), updatedAt)

	// Stale push with older updatedAt must be ignored and return server updatedAt.
	stale := &PlaygroundSession{
		UserId:          101,
		SessionId:       "sess-1",
		Title:           "Stale title",
		Pinned:          false,
		Model:           "old-model",
		MessageCount:    1,
		ConfigJson:      `{"model":"old-model"}`,
		MessagesJson:    `[{"id":"m1"}]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 1500,
	}
	applied, updatedAt, err = UpsertPlaygroundSession(stale)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, int64(2000), updatedAt)

	got, err := GetPlaygroundSessionByID(101, "sess-1")
	require.NoError(t, err)
	assert.Equal(t, "First title", got.Title)
	assert.True(t, got.Pinned)

	// Newer push clearing zero-value fields (Pinned=false, Title="", MessageCount=0) must persist.
	newer := &PlaygroundSession{
		UserId:          101,
		SessionId:       "sess-1",
		Title:           "",
		Pinned:          false,
		Model:           "claude-sonnet-4",
		MessageCount:    0,
		ConfigJson:      `{"model":"claude-sonnet-4"}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 3000,
	}
	applied, updatedAt, err = UpsertPlaygroundSession(newer)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, int64(3000), updatedAt)

	got, err = GetPlaygroundSessionByID(101, "sess-1")
	require.NoError(t, err)
	assert.Equal(t, "", got.Title)
	assert.False(t, got.Pinned)
	assert.Equal(t, "claude-sonnet-4", got.Model)
	assert.Equal(t, 0, got.MessageCount)
	assert.Equal(t, `[]`, got.MessagesJson)
}

func TestPlaygroundSessionUserIsolation(t *testing.T) {
	cleanupPlaygroundSessions(t)

	_, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          201,
		SessionId:       "shared-id",
		Title:           "User 201 chat",
		Model:           "gemini-2.5-pro",
		MessageCount:    1,
		ConfigJson:      `{"model":"gemini-2.5-pro"}`,
		MessagesJson:    `[{"id":"a"}]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	})
	require.NoError(t, err)

	_, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          202,
		SessionId:       "shared-id",
		Title:           "User 202 chat",
		Model:           "gpt-5",
		MessageCount:    3,
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[{"id":"b"}]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2500,
	})
	require.NoError(t, err)

	s201, err := GetPlaygroundSessionByID(201, "shared-id")
	require.NoError(t, err)
	assert.Equal(t, "User 201 chat", s201.Title)

	s202, err := GetPlaygroundSessionByID(202, "shared-id")
	require.NoError(t, err)
	assert.Equal(t, "User 202 chat", s202.Title)

	require.NoError(t, DeletePlaygroundSession(201, "shared-id"))

	_, err = GetPlaygroundSessionByID(201, "shared-id")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Deleting user 201's session must not affect user 202's session with the same ID.
	s202After, err := GetPlaygroundSessionByID(202, "shared-id")
	require.NoError(t, err)
	assert.Equal(t, "User 202 chat", s202After.Title)
}

func TestPlaygroundSessionSoftDeleteTombstoneAndResurrectionGuard(t *testing.T) {
	cleanupPlaygroundSessions(t)

	now := time.Now().UnixMilli()
	_, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          301,
		SessionId:       "sess-del",
		Title:           "To be deleted",
		Model:           "gpt-5",
		MessageCount:    2,
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[{"id":"m1","content":"large-base64-placeholder"}]`,
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: now - 2000,
	})
	require.NoError(t, err)

	require.NoError(t, DeletePlaygroundSession(301, "sess-del"))

	// Idempotent second delete succeeds.
	require.NoError(t, DeletePlaygroundSession(301, "sess-del"))

	// Verify heavy blobs were cleared immediately on soft-deleted row.
	var raw PlaygroundSession
	require.NoError(t, DB.Unscoped().Where("user_id = ? AND session_id = ?", 301, "sess-del").First(&raw).Error)
	assert.True(t, raw.DeletedAt.Valid)
	assert.Empty(t, raw.ConfigJson)
	assert.Empty(t, raw.MessagesJson)
	assert.Zero(t, raw.MessageCount)

	summaries, deleted, err := ListPlaygroundSessionSummaries(301)
	require.NoError(t, err)
	assert.Empty(t, summaries)
	require.Len(t, deleted, 1)
	assert.Equal(t, "sess-del", deleted[0].Id)
	assert.Greater(t, deleted[0].DeletedAt, int64(0))

	// Stale push older than delete tombstone must be rejected.
	applied, deletedAtMs, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          301,
		SessionId:       "sess-del",
		Title:           "Stale resurrection",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: deleted[0].DeletedAt - 10,
	})
	assert.ErrorIs(t, err, ErrPlaygroundSessionDeleted)
	assert.False(t, applied)
	assert.Equal(t, deleted[0].DeletedAt, deletedAtMs)

	// Strictly newer offline edit after delete tombstone restores the session cleanly.
	applied, restoredAt, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          301,
		SessionId:       "sess-del",
		Title:           "Restored after newer edit",
		Model:           "gpt-5",
		MessageCount:    1,
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[{"id":"m2"}]`,
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: deleted[0].DeletedAt + 5000,
	})
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, deleted[0].DeletedAt+5000, restoredAt)

	summaries, deleted, err = ListPlaygroundSessionSummaries(301)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "Restored after newer edit", summaries[0].Title)
	assert.Empty(t, deleted)
}

func TestPlaygroundSessionLimitEnforcement(t *testing.T) {
	cleanupPlaygroundSessions(t)

	// Bulk-insert MaxPlaygroundSessionsPerUser active sessions directly for speed.
	batch := make([]PlaygroundSession, MaxPlaygroundSessionsPerUser)
	for i := 0; i < MaxPlaygroundSessionsPerUser; i++ {
		batch[i] = PlaygroundSession{
			UserId:          401,
			SessionId:       fmt.Sprintf("sess-%03d", i),
			Title:           "Chat",
			ConfigJson:      `{}`,
			MessagesJson:    `[]`,
			ClientCreatedAt: int64(1000 + i),
			ClientUpdatedAt: int64(1000 + i),
		}
	}
	require.NoError(t, DB.CreateInBatches(batch, 100).Error)

	// Inserting one more must fail with ErrPlaygroundSessionLimitExceeded.
	applied, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          401,
		SessionId:       "sess-overflow",
		Title:           "Overflow",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 9000,
		ClientUpdatedAt: 9000,
	})
	assert.ErrorIs(t, err, ErrPlaygroundSessionLimitExceeded)
	assert.False(t, applied)

	// Updating an existing session at the limit must still succeed.
	applied, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          401,
		SessionId:       "sess-000",
		Title:           "Updated existing",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 9500,
	})
	require.NoError(t, err)
	assert.True(t, applied)

	// Deleting one session frees a slot for a new insert.
	require.NoError(t, DeletePlaygroundSession(401, "sess-001"))
	applied, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          401,
		SessionId:       "sess-new-after-delete",
		Title:           "Fits now",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 9600,
		ClientUpdatedAt: 9600,
	})
	require.NoError(t, err)
	assert.True(t, applied)
}

func TestPlaygroundSessionCleanedUpOnHardDeleteUser(t *testing.T) {
	cleanupPlaygroundSessions(t)

	userA := &User{Username: "pg_sync_a", Password: "pw", DisplayName: "A", AffCode: "pga1"}
	userB := &User{Username: "pg_sync_b", Password: "pw", DisplayName: "B", AffCode: "pgb2"}
	require.NoError(t, DB.Create(userA).Error)
	require.NoError(t, DB.Create(userB).Error)

	_, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          userA.Id,
		SessionId:       "a-1",
		Title:           "A1",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	})
	require.NoError(t, err)
	_, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          userA.Id,
		SessionId:       "a-2",
		Title:           "A2",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	})
	require.NoError(t, err)
	require.NoError(t, DeletePlaygroundSession(userA.Id, "a-2"))

	_, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          userB.Id,
		SessionId:       "b-1",
		Title:           "B1",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	})
	require.NoError(t, err)

	require.NoError(t, HardDeleteUserById(userA.Id))

	var countA int64
	require.NoError(t, DB.Unscoped().Model(&PlaygroundSession{}).Where("user_id = ?", userA.Id).Count(&countA).Error)
	assert.Zero(t, countA)

	var countB int64
	require.NoError(t, DB.Unscoped().Model(&PlaygroundSession{}).Where("user_id = ?", userB.Id).Count(&countB).Error)
	assert.Equal(t, int64(1), countB)
}

func TestPlaygroundSessionDynamicLimitAndUnlimited(t *testing.T) {
	cleanupPlaygroundSessions(t)
	origMax := operation_setting.GetPlaygroundSetting().MaxSessionsPerUser
	t.Cleanup(func() {
		operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = origMax
	})

	operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = 2

	for i := 1; i <= 2; i++ {
		applied, _, err := UpsertPlaygroundSession(&PlaygroundSession{
			UserId:          501,
			SessionId:       fmt.Sprintf("dyn-%d", i),
			Title:           fmt.Sprintf("Chat %d", i),
			ConfigJson:      `{}`,
			MessagesJson:    `[]`,
			ClientCreatedAt: int64(1000 * i),
			ClientUpdatedAt: int64(1000 * i),
		})
		require.NoError(t, err)
		assert.True(t, applied)
	}

	// Third session hits configured cap of 2.
	applied, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          501,
		SessionId:       "dyn-3",
		Title:           "Blocked",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 3000,
		ClientUpdatedAt: 3000,
	})
	assert.ErrorIs(t, err, ErrPlaygroundSessionLimitExceeded)
	assert.Contains(t, err.Error(), "(2)")
	assert.False(t, applied)

	// Lowering the cap below current count still allows updating existing sessions.
	operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = 1
	applied, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          501,
		SessionId:       "dyn-1",
		Title:           "Updated while over cap",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 4000,
	})
	require.NoError(t, err)
	assert.True(t, applied)

	// Setting limit to 0 disables the cap (unlimited).
	operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = 0
	applied, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          501,
		SessionId:       "dyn-3",
		Title:           "Allowed when unlimited",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: 5000,
		ClientUpdatedAt: 5000,
	})
	require.NoError(t, err)
	assert.True(t, applied)
}

func TestPlaygroundSessionCleanupExpiredPreservesPinnedAndLeavesTombstones(t *testing.T) {
	cleanupPlaygroundSessions(t)

	cutoffMs := int64(10_000_000)

	sessions := []*PlaygroundSession{
		{
			UserId:          601,
			SessionId:       "expired-unpinned",
			Title:           "Old unpinned",
			Pinned:          false,
			MessageCount:    3,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"m1","content":"heavy-payload"}]`,
			ClientCreatedAt: cutoffMs - 5000,
			ClientUpdatedAt: cutoffMs - 1,
		},
		{
			UserId:          601,
			SessionId:       "expired-pinned",
			Title:           "Old favorite",
			Pinned:          true,
			MessageCount:    4,
			ConfigJson:      `{"model":"gemini-2.5-pro"}`,
			MessagesJson:    `[{"id":"m2","content":"keep-me"}]`,
			ClientCreatedAt: cutoffMs - 9000,
			ClientUpdatedAt: cutoffMs - 5000,
		},
		{
			UserId:          601,
			SessionId:       "exact-cutoff-unpinned",
			Title:           "Boundary unpinned",
			Pinned:          false,
			MessageCount:    1,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"m3"}]`,
			ClientCreatedAt: cutoffMs - 1000,
			ClientUpdatedAt: cutoffMs,
		},
		{
			UserId:          601,
			SessionId:       "fresh-unpinned",
			Title:           "Recent unpinned",
			Pinned:          false,
			MessageCount:    2,
			ConfigJson:      `{"model":"gpt-5"}`,
			MessagesJson:    `[{"id":"m4"}]`,
			ClientCreatedAt: cutoffMs,
			ClientUpdatedAt: cutoffMs + 1,
		},
		{
			UserId:          601,
			SessionId:       "already-deleted",
			Title:           "Deleted earlier",
			Pinned:          false,
			MessageCount:    1,
			ConfigJson:      `{}`,
			MessagesJson:    `[]`,
			ClientCreatedAt: cutoffMs - 8000,
			ClientUpdatedAt: cutoffMs - 7000,
		},
	}
	for _, s := range sessions {
		_, _, err := UpsertPlaygroundSession(s)
		require.NoError(t, err)
	}
	require.NoError(t, DeletePlaygroundSession(601, "already-deleted"))

	reclaimed, err := CleanupExpiredPlaygroundSessions(cutoffMs, 200)
	require.NoError(t, err)
	assert.Equal(t, int64(1), reclaimed)

	// Re-running cleanup immediately must be a no-op.
	reclaimedAgain, err := CleanupExpiredPlaygroundSessions(cutoffMs, 200)
	require.NoError(t, err)
	assert.Zero(t, reclaimedAgain)

	// Pinned, exact-cutoff, and fresh sessions must remain active with intact payloads.
	pinnedRow, err := GetPlaygroundSessionByID(601, "expired-pinned")
	require.NoError(t, err)
	assert.True(t, pinnedRow.Pinned)
	assert.Equal(t, `[{"id":"m2","content":"keep-me"}]`, pinnedRow.MessagesJson)
	assert.Equal(t, 4, pinnedRow.MessageCount)

	_, err = GetPlaygroundSessionByID(601, "exact-cutoff-unpinned")
	require.NoError(t, err)
	_, err = GetPlaygroundSessionByID(601, "fresh-unpinned")
	require.NoError(t, err)

	// Expired unpinned session must be soft-deleted with cleared payloads and exposed as a tombstone.
	_, err = GetPlaygroundSessionByID(601, "expired-unpinned")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	var raw PlaygroundSession
	require.NoError(t, DB.Unscoped().Where("user_id = ? AND session_id = ?", 601, "expired-unpinned").First(&raw).Error)
	assert.True(t, raw.DeletedAt.Valid)
	assert.Empty(t, raw.ConfigJson)
	assert.Empty(t, raw.MessagesJson)
	assert.Zero(t, raw.MessageCount)

	summaries, deleted, err := ListPlaygroundSessionSummaries(601)
	require.NoError(t, err)
	assert.Len(t, summaries, 3)
	deletedIds := make([]string, 0, len(deleted))
	for _, d := range deleted {
		deletedIds = append(deletedIds, d.Id)
	}
	assert.ElementsMatch(t, []string{"expired-unpinned", "already-deleted"}, deletedIds)

	// Offline client with stale timestamp must not resurrect the TTL-reclaimed session.
	applied, _, err := UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          601,
		SessionId:       "expired-unpinned",
		Title:           "Offline resurrection attempt",
		ConfigJson:      `{}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: cutoffMs - 5000,
		ClientUpdatedAt: cutoffMs - 1,
	})
	assert.ErrorIs(t, err, ErrPlaygroundSessionDeleted)
	assert.False(t, applied)
}

func TestPlaygroundSessionCleanupExpiredMultiBatch(t *testing.T) {
	cleanupPlaygroundSessions(t)

	cutoffMs := int64(20_000_000)
	for i := 0; i < 5; i++ {
		_, _, err := UpsertPlaygroundSession(&PlaygroundSession{
			UserId:          602,
			SessionId:       fmt.Sprintf("batch-unpinned-%d", i),
			Title:           "Expired",
			Pinned:          false,
			ConfigJson:      `{"m":1}`,
			MessagesJson:    `[{"id":"x"}]`,
			ClientCreatedAt: cutoffMs - 2000,
			ClientUpdatedAt: cutoffMs - int64(i+1),
		})
		require.NoError(t, err)
	}
	for i := 0; i < 2; i++ {
		_, _, err := UpsertPlaygroundSession(&PlaygroundSession{
			UserId:          602,
			SessionId:       fmt.Sprintf("batch-pinned-%d", i),
			Title:           "Favorite",
			Pinned:          true,
			ConfigJson:      `{"m":1}`,
			MessagesJson:    `[{"id":"y"}]`,
			ClientCreatedAt: cutoffMs - 2000,
			ClientUpdatedAt: cutoffMs - int64(i+10),
		})
		require.NoError(t, err)
	}

	reclaimed, err := CleanupExpiredPlaygroundSessions(cutoffMs, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(5), reclaimed)

	summaries, deleted, err := ListPlaygroundSessionSummaries(602)
	require.NoError(t, err)
	assert.Len(t, summaries, 2)
	for _, s := range summaries {
		assert.True(t, s.Pinned)
	}
	assert.Len(t, deleted, 5)
}

func TestPlaygroundSessionConcurrentUpsert(t *testing.T) {
	cleanupPlaygroundSessions(t)

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, _, errs[idx] = UpsertPlaygroundSession(&PlaygroundSession{
				UserId:          701,
				SessionId:       "race-sess",
				Title:           fmt.Sprintf("Title %d", idx),
				Model:           "gpt-5",
				MessageCount:    idx + 1,
				ConfigJson:      `{"model":"gpt-5"}`,
				MessagesJson:    fmt.Sprintf(`[{"id":"m%d"}]`, idx),
				ClientCreatedAt: 1000,
				ClientUpdatedAt: int64(2000 + idx*100),
			})
		}(i)
	}

	close(start)
	wg.Wait()

	for i, err := range errs {
		require.NoError(t, err, "worker %d should not fail on concurrent upsert", i)
	}

	got, err := GetPlaygroundSessionByID(701, "race-sess")
	require.NoError(t, err)
	assert.Equal(t, int64(2000+(workers-1)*100), got.ClientUpdatedAt)
	assert.Equal(t, fmt.Sprintf("Title %d", workers-1), got.Title)
}

func TestIsPlaygroundDuplicateKeyError(t *testing.T) {
	assert.False(t, isPlaygroundDuplicateKeyError(nil))
	assert.False(t, isPlaygroundDuplicateKeyError(errors.New("some other db error")))
	assert.True(t, isPlaygroundDuplicateKeyError(gorm.ErrDuplicatedKey))
	assert.True(t, isPlaygroundDuplicateKeyError(errors.New(`ERROR: duplicate key value violates unique constraint "idx_playground_user_session" (SQLSTATE 23505)`)))
	assert.True(t, isPlaygroundDuplicateKeyError(errors.New(`Error 1062 (23000): Duplicate entry '1-sess-1' for key 'idx_playground_user_session'`)))
	assert.True(t, isPlaygroundDuplicateKeyError(errors.New(`UNIQUE constraint failed: playground_sessions.user_id, playground_sessions.session_id`)))
}
