package model

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cleanupPlaygroundFolders(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		DB.Exec("DELETE FROM playground_folders")
		DB.Exec("DELETE FROM playground_sessions")
		DB.Exec("DELETE FROM users")
	})
}

func TestPlaygroundFolderUpsertLWWAndIsolation(t *testing.T) {
	cleanupPlaygroundFolders(t)

	applied, updatedAt, err := UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          301,
		FolderId:        "folder-1",
		Name:            "Work",
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2000,
	})
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, int64(2000), updatedAt)

	// Stale push is ignored.
	applied, updatedAt, err = UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          301,
		FolderId:        "folder-1",
		Name:            "Stale",
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 1500,
	})
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, int64(2000), updatedAt)

	// Newer push updates name.
	applied, updatedAt, err = UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          301,
		FolderId:        "folder-1",
		Name:            "Projects",
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 3000,
	})
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, int64(3000), updatedAt)

	// Same folder ID for another user is isolated.
	applied, _, err = UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          302,
		FolderId:        "folder-1",
		Name:            "Other User",
		ClientCreatedAt: 1000,
		ClientUpdatedAt: 2500,
	})
	require.NoError(t, err)
	assert.True(t, applied)

	folders301, deleted301, err := ListPlaygroundFolders(301)
	require.NoError(t, err)
	require.Len(t, folders301, 1)
	assert.Empty(t, deleted301)
	assert.Equal(t, "Projects", folders301[0].Name)

	folders302, _, err := ListPlaygroundFolders(302)
	require.NoError(t, err)
	require.Len(t, folders302, 1)
	assert.Equal(t, "Other User", folders302[0].Name)
}

func TestPlaygroundFolderDeleteDissolvesSessionsAndTombstoneGuard(t *testing.T) {
	cleanupPlaygroundFolders(t)

	now := time.Now().UnixMilli()
	_, _, err := UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          401,
		FolderId:        "f-del",
		Name:            "Archive",
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: now - 4000,
	})
	require.NoError(t, err)

	// One session with older timestamp, one with future timestamp (clock ahead).
	futureTs := now + 60_000
	_, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          401,
		SessionId:       "s-past",
		Title:           "Past chat",
		FolderId:        "f-del",
		Model:           "gpt-5",
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: now - 3000,
	})
	require.NoError(t, err)
	_, _, err = UpsertPlaygroundSession(&PlaygroundSession{
		UserId:          401,
		SessionId:       "s-future",
		Title:           "Future chat",
		FolderId:        "f-del",
		Model:           "gpt-5",
		ConfigJson:      `{"model":"gpt-5"}`,
		MessagesJson:    `[]`,
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: futureTs,
	})
	require.NoError(t, err)

	require.NoError(t, DeletePlaygroundFolder(401, "f-del"))

	// Folder is soft-deleted and returned in tombstones.
	folders, deletedFolders, err := ListPlaygroundFolders(401)
	require.NoError(t, err)
	assert.Empty(t, folders)
	require.Len(t, deletedFolders, 1)
	assert.Equal(t, "f-del", deletedFolders[0].Id)

	// Contained sessions are dissolved (folder_id == "") and their timestamps advance monotonically.
	pastSess, err := GetPlaygroundSessionByID(401, "s-past")
	require.NoError(t, err)
	assert.Equal(t, "", pastSess.FolderId)
	assert.GreaterOrEqual(t, pastSess.ClientUpdatedAt, now)

	futureSess, err := GetPlaygroundSessionByID(401, "s-future")
	require.NoError(t, err)
	assert.Equal(t, "", futureSess.FolderId)
	assert.Equal(t, futureTs+1, futureSess.ClientUpdatedAt)

	// Stale push against deleted folder returns ErrPlaygroundFolderDeleted.
	applied, _, err := UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          401,
		FolderId:        "f-del",
		Name:            "Stale",
		ClientCreatedAt: now - 5000,
		ClientUpdatedAt: now - 2000,
	})
	assert.False(t, applied)
	assert.True(t, errors.Is(err, ErrPlaygroundFolderDeleted))
}

func TestPlaygroundFolderLimitAndUserHardDelete(t *testing.T) {
	cleanupPlaygroundFolders(t)

	user := &User{
		Username: "folder_limit_user",
		Password: "secret",
	}
	require.NoError(t, DB.Create(user).Error)

	for i := 0; i < MaxPlaygroundFoldersPerUser; i++ {
		_, _, err := UpsertPlaygroundFolder(&PlaygroundFolder{
			UserId:          user.Id,
			FolderId:        fmt.Sprintf("f-%d", i),
			Name:            fmt.Sprintf("Folder %d", i),
			ClientCreatedAt: int64(1000 + i),
			ClientUpdatedAt: int64(1000 + i),
		})
		require.NoError(t, err)
	}

	_, _, err := UpsertPlaygroundFolder(&PlaygroundFolder{
		UserId:          user.Id,
		FolderId:        "f-overflow",
		Name:            "Overflow",
		ClientCreatedAt: 9999,
		ClientUpdatedAt: 9999,
	})
	assert.True(t, errors.Is(err, ErrPlaygroundFolderLimitExceeded))

	require.NoError(t, HardDeleteUserById(user.Id))
	var count int64
	require.NoError(t, DB.Unscoped().Model(&PlaygroundFolder{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}
