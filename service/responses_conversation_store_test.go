package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func newTestResponsesConversationStore(ttl time.Duration, memoryBudget, maxBytes int64) (*responsesConversationStore, func(time.Duration)) {
	store := newResponsesConversationStore(ttl, memoryBudget, maxBytes)
	current := time.Now()
	store.now = func() time.Time { return current }
	return store, func(d time.Duration) { current = current.Add(d) }
}

func enableResponsesConversationDiskCache(t *testing.T, maxSizeMB int) {
	t.Helper()
	original := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: maxSizeMB, Path: t.TempDir()})
	t.Cleanup(func() { common.SetDiskCacheConfig(original) })
}

func requireConversation(t *testing.T, store *responsesConversationStore, key, want string) {
	t.Helper()
	got, ok := store.load(key)
	require.True(t, ok, "expected %q to load", key)
	require.Equal(t, want, string(got))
}

func requireNoConversation(t *testing.T, store *responsesConversationStore, key string) {
	t.Helper()
	_, ok := store.load(key)
	require.False(t, ok, "expected %q to miss", key)
}

func conversationFileCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir(common.GetDiskCacheDir())
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return len(entries)
}

func TestResponsesConversationStoreMemoryCreateLoad(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	requireNoConversation(t, store, "missing")

	input := []byte(`{"a":1},{"a":2}`)
	store.create("k", input)
	input[0] = 'X'
	requireConversation(t, store, "k", `{"a":1},{"a":2}`)

	got, _ := store.load("k")
	got[0] = 'Y'
	requireConversation(t, store, "k", `{"a":1},{"a":2}`)
}

func TestResponsesConversationStoreMemoryExtend(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	require.False(t, store.extend("missing", "next", []byte(`{"b":1}`)))
	requireNoConversation(t, store, "next")

	store.create("k1", []byte(`{"a":1}`))
	require.True(t, store.extend("k1", "k2", []byte(`{"b":2},{"c":3}`)))
	requireNoConversation(t, store, "k1")
	requireConversation(t, store, "k2", `{"a":1},{"b":2},{"c":3}`)
	require.Equal(t, int64(len(`{"a":1},{"b":2},{"c":3}`)), store.memoryUsed)

	require.True(t, store.extend("k2", "k3", nil))
	requireConversation(t, store, "k3", `{"a":1},{"b":2},{"c":3}`)

	store.create("empty", nil)
	require.True(t, store.extend("empty", "first", []byte(`{"a":1}`)))
	requireConversation(t, store, "first", `{"a":1}`)
}

func TestResponsesConversationStoreMemoryExpiry(t *testing.T) {
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.create("k", []byte(`{"a":1}`))
	advance(49 * time.Millisecond)
	requireConversation(t, store, "k", `{"a":1}`)
	advance(time.Millisecond)
	requireNoConversation(t, store, "k")
	require.Empty(t, store.entries)
	require.Zero(t, store.memoryUsed)

	store.create("a", []byte(`{"a":1}`))
	store.create("b", []byte(`{"b":1}`))
	advance(25 * time.Millisecond)
	store.create("c", []byte(`{"c":1}`))
	advance(25 * time.Millisecond)
	store.sweep()
	require.Len(t, store.entries, 1)
	requireConversation(t, store, "c", `{"c":1}`)
	require.Equal(t, int64(len(`{"c":1}`)), store.memoryUsed)

	store.create("old", []byte(`{"o":1}`))
	advance(50 * time.Millisecond)
	require.False(t, store.extend("old", "new", []byte(`{"n":1}`)))
	requireNoConversation(t, store, "new")
}

func TestResponsesConversationStoreMemoryKeepAlive(t *testing.T) {
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.keepAlive("missing")
	requireNoConversation(t, store, "missing")

	store.create("k", []byte(`{"a":1}`))
	advance(40 * time.Millisecond)
	store.keepAlive("k")
	advance(40 * time.Millisecond)
	requireConversation(t, store, "k", `{"a":1}`)
	advance(10 * time.Millisecond)
	requireNoConversation(t, store, "k")

	store.create("gone", []byte(`{"a":1}`))
	advance(50 * time.Millisecond)
	store.keepAlive("gone")
	requireNoConversation(t, store, "gone")
}

func TestResponsesConversationStoreMemoryBudgetEvictsLeastRecentlyUsed(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 30, 100)

	store.create("a", []byte("0123456789"))
	store.create("b", []byte("0123456789"))
	store.create("c", []byte("0123456789"))
	store.keepAlive("a")
	store.create("d", []byte("0123456789"))

	requireNoConversation(t, store, "b")
	requireConversation(t, store, "a", "0123456789")
	requireConversation(t, store, "c", "0123456789")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, int64(30), store.memoryUsed)

	require.True(t, store.extend("a", "a2", []byte("01234")))
	requireNoConversation(t, store, "c")
	requireConversation(t, store, "a2", "0123456789,01234")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, int64(26), store.memoryUsed)
}

func TestResponsesConversationStoreMemoryBudgetKeepsJustWritten(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 10, 100)

	store.create("small", []byte("0123"))
	store.create("big", []byte("0123456789012345678901234"))

	requireNoConversation(t, store, "small")
	requireConversation(t, store, "big", "0123456789012345678901234")
	require.Equal(t, int64(25), store.memoryUsed)
}

func TestResponsesConversationStoreMemoryCap(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 20)

	store.create("big", []byte("012345678901234567890"))
	requireNoConversation(t, store, "big")
	require.Zero(t, store.memoryUsed)

	store.create("k", []byte("0123456789"))
	store.create("k", []byte("012345678901234567890"))
	requireNoConversation(t, store, "k")
	require.Zero(t, store.memoryUsed)

	store.create("p", []byte("0123456789"))
	require.False(t, store.extend("p", "q", []byte("0123456789")))
	requireNoConversation(t, store, "p")
	requireNoConversation(t, store, "q")
	require.Empty(t, store.entries)
	require.Zero(t, store.memoryUsed)

	store.create("exact", []byte("0123456789"))
	require.True(t, store.extend("exact", "exact2", []byte("012345678")))
	requireConversation(t, store, "exact2", "0123456789,012345678")
}

func TestResponsesConversationStoreDiskCreateLoad(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	data := `{"a":1},{"a":2}`
	store.create("k", []byte(data))

	c := store.entries["k"]
	require.NotEmpty(t, c.path)
	require.Nil(t, c.data)
	require.Zero(t, store.memoryUsed)
	require.Equal(t, 1, conversationFileCount(t))
	require.Equal(t, filepath.Join(common.GetDiskCacheDir(), filepath.Base(c.path)), c.path)
	onDisk, err := os.ReadFile(c.path)
	require.NoError(t, err)
	require.Equal(t, data, string(onDisk))

	requireConversation(t, store, "k", data)

	after := common.GetDiskCacheStats()
	require.Equal(t, before.ActiveDiskFiles+1, after.ActiveDiskFiles)
	require.Equal(t, before.CurrentDiskUsageBytes+int64(len(data)), after.CurrentDiskUsageBytes)

	store.create("k", []byte(`{"b":1}`))
	require.Equal(t, 1, conversationFileCount(t))
	requireConversation(t, store, "k", `{"b":1}`)
	require.Equal(t, before.CurrentDiskUsageBytes+int64(len(`{"b":1}`)), common.GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestResponsesConversationStoreDiskExtend(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	store.create("k1", []byte(`{"a":1}`))
	path := store.entries["k1"].path

	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, MaxSizeMB: 0, Path: common.GetDiskCachePath()})
	require.True(t, store.extend("k1", "k2", []byte(`{"b":2}`)))

	requireNoConversation(t, store, "k1")
	require.Equal(t, path, store.entries["k2"].path)
	onDisk, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, `{"a":1},{"b":2}`, string(onDisk))
	requireConversation(t, store, "k2", `{"a":1},{"b":2}`)
	require.Equal(t, 1, conversationFileCount(t))

	after := common.GetDiskCacheStats()
	require.Equal(t, before.ActiveDiskFiles+1, after.ActiveDiskFiles)
	require.Equal(t, before.CurrentDiskUsageBytes+int64(len(`{"a":1},{"b":2}`)), after.CurrentDiskUsageBytes)

	require.True(t, store.extend("k2", "k3", nil))
	requireConversation(t, store, "k3", `{"a":1},{"b":2}`)

	require.False(t, store.extend("missing", "k4", []byte(`{"c":3}`)))
}

func TestResponsesConversationStoreDiskExtendEmptyBlob(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	store.create("empty", nil)
	require.NotEmpty(t, store.entries["empty"].path)
	require.True(t, store.extend("empty", "first", []byte(`{"a":1}`)))
	requireConversation(t, store, "first", `{"a":1}`)
	require.True(t, store.extend("first", "second", []byte(`{"b":2}`)))
	requireConversation(t, store, "second", `{"a":1},{"b":2}`)
	require.Equal(t, before.CurrentDiskUsageBytes+int64(len(`{"a":1},{"b":2}`)), common.GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestResponsesConversationStoreDiskExpiryDeletesFile(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.create("loaded", []byte(`{"a":1}`))
	store.create("swept", []byte(`{"b":2}`))
	require.Equal(t, 2, conversationFileCount(t))

	advance(50 * time.Millisecond)
	requireNoConversation(t, store, "loaded")
	require.Equal(t, 1, conversationFileCount(t))
	store.sweep()
	require.Equal(t, 0, conversationFileCount(t))
	require.Empty(t, store.entries)

	after := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
}

func TestResponsesConversationStoreDiskCapDeletesFile(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 20)

	store.create("big", []byte("012345678901234567890"))
	require.Equal(t, 0, conversationFileCount(t))

	store.create("p", []byte("0123456789"))
	require.Equal(t, 1, conversationFileCount(t))
	require.False(t, store.extend("p", "q", []byte("0123456789")))
	require.Equal(t, 0, conversationFileCount(t))
	requireNoConversation(t, store, "p")
	requireNoConversation(t, store, "q")

	after := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
}

func TestResponsesConversationStoreDiskExternallyDeletedFile(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	data := []byte(`{"a":1}`)
	store.create("loaded", data)
	store.create("extended", data)
	for _, key := range []string{"loaded", "extended"} {
		require.NoError(t, os.Remove(store.entries[key].path))
		common.DecrementDiskFiles(int64(len(data)))
	}
	afterCleanup := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, afterCleanup.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, afterCleanup.ActiveDiskFiles)

	requireNoConversation(t, store, "loaded")
	require.False(t, store.extend("extended", "extended2", []byte(`{"b":2}`)))
	requireNoConversation(t, store, "extended")
	requireNoConversation(t, store, "extended2")
	require.Empty(t, store.entries)

	afterMiss := common.GetDiskCacheStats()
	require.Equal(t, afterCleanup.CurrentDiskUsageBytes, afterMiss.CurrentDiskUsageBytes)
	require.Equal(t, afterCleanup.ActiveDiskFiles, afterMiss.ActiveDiskFiles)
}

func TestResponsesConversationStoreDiskFallsBackToMemoryWhenTooSmall(t *testing.T) {
	enableResponsesConversationDiskCache(t, 1)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 4<<20, 4<<20)

	data := strings.Repeat("x", 1<<20+1)
	store.create("k", []byte(data))

	c := store.entries["k"]
	require.Empty(t, c.path)
	require.Equal(t, int64(len(data)), store.memoryUsed)
	require.Equal(t, 0, conversationFileCount(t))
	requireConversation(t, store, "k", data)
	require.Equal(t, before.CurrentDiskUsageBytes, common.GetDiskCacheStats().CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, common.GetDiskCacheStats().ActiveDiskFiles)
}
