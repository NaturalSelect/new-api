package service

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func segmentLen(t *testing.T, items string) int64 {
	t.Helper()
	segment, err := compressConversationSegment([]byte(items))
	require.NoError(t, err)
	return int64(len(segment))
}

func readConversationFile(t *testing.T, path string) (storedLen int64, items string) {
	t.Helper()
	stored, err := os.ReadFile(path)
	require.NoError(t, err)
	decoded, err := decompressConversation(stored)
	require.NoError(t, err)
	return int64(len(stored)), string(decoded)
}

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
	require.Equal(t, segmentLen(t, `{"a":1}`)+segmentLen(t, `,{"b":2},{"c":3}`), store.memoryUsed)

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
	require.Equal(t, segmentLen(t, `{"c":1}`), store.memoryUsed)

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
	full := segmentLen(t, "0123456789")
	store, _ := newTestResponsesConversationStore(time.Minute, 3*full, 100)

	store.create("a", []byte("0123456789"))
	store.create("b", []byte("0123456789"))
	store.create("c", []byte("0123456789"))
	store.keepAlive("a")
	store.create("d", []byte("0123456789"))

	requireNoConversation(t, store, "b")
	requireConversation(t, store, "a", "0123456789")
	requireConversation(t, store, "c", "0123456789")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, 3*full, store.memoryUsed)

	require.True(t, store.extend("a", "a2", []byte("01234")))
	requireNoConversation(t, store, "c")
	requireConversation(t, store, "a2", "0123456789,01234")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, 2*full+segmentLen(t, ",01234"), store.memoryUsed)
}

func TestResponsesConversationStoreMemoryBudgetKeepsJustWritten(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, segmentLen(t, "0123")+1, 100)

	store.create("small", []byte("0123"))
	store.create("big", []byte("0123456789012345678901234"))

	requireNoConversation(t, store, "small")
	requireConversation(t, store, "big", "0123456789012345678901234")
	require.Equal(t, segmentLen(t, "0123456789012345678901234"), store.memoryUsed)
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
	onDiskLen, onDisk := readConversationFile(t, c.path)
	require.Equal(t, data, onDisk)
	require.Equal(t, onDiskLen, c.size)

	requireConversation(t, store, "k", data)

	after := common.GetDiskCacheStats()
	require.Equal(t, before.ActiveDiskFiles+1, after.ActiveDiskFiles)
	require.Equal(t, before.CurrentDiskUsageBytes+onDiskLen, after.CurrentDiskUsageBytes)

	store.create("k", []byte(`{"b":1}`))
	require.Equal(t, 1, conversationFileCount(t))
	requireConversation(t, store, "k", `{"b":1}`)
	require.Equal(t, before.CurrentDiskUsageBytes+segmentLen(t, `{"b":1}`), common.GetDiskCacheStats().CurrentDiskUsageBytes)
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
	onDiskLen, onDisk := readConversationFile(t, path)
	require.Equal(t, `{"a":1},{"b":2}`, onDisk)
	require.Equal(t, onDiskLen, store.entries["k2"].size)
	requireConversation(t, store, "k2", `{"a":1},{"b":2}`)
	require.Equal(t, 1, conversationFileCount(t))

	after := common.GetDiskCacheStats()
	require.Equal(t, before.ActiveDiskFiles+1, after.ActiveDiskFiles)
	require.Equal(t, before.CurrentDiskUsageBytes+onDiskLen, after.CurrentDiskUsageBytes)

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
	onDiskLen, _ := readConversationFile(t, store.entries["second"].path)
	require.Equal(t, before.CurrentDiskUsageBytes+onDiskLen, common.GetDiskCacheStats().CurrentDiskUsageBytes)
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
		common.DecrementDiskFiles(store.entries[key].size)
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

	data := make([]byte, 1<<20+1)
	_, err := rand.Read(data)
	require.NoError(t, err)
	store.create("k", data)

	c := store.entries["k"]
	require.Empty(t, c.path)
	require.Greater(t, c.size, int64(1<<20))
	require.Equal(t, c.size, store.memoryUsed)
	require.Equal(t, 0, conversationFileCount(t))
	got, ok := store.load("k")
	require.True(t, ok)
	require.Equal(t, data, got)
	require.Equal(t, before.CurrentDiskUsageBytes, common.GetDiskCacheStats().CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, common.GetDiskCacheStats().ActiveDiskFiles)
}

func TestResponsesConversationStoreMemoryCompressesRepetitiveItems(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	items := strings.Repeat(`{"type":"message","role":"user","content":"the same words again"},`, 2000)
	items = strings.TrimSuffix(items, ",")
	store.create("k", []byte(items))

	require.Less(t, store.memoryUsed*4, int64(len(items)))
	require.Equal(t, store.memoryUsed, store.entries["k"].size)
	require.Equal(t, int64(len(items)), store.entries["k"].rawSize)
	requireConversation(t, store, "k", items)
}

func TestResponsesConversationStoreDiskCompressesAndAccountsStoredBytes(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	items := strings.TrimSuffix(strings.Repeat(`{"type":"message","role":"user","content":"the same words again"},`, 2000), ",")
	store.create("k", []byte(items))
	storedLen, onDisk := readConversationFile(t, store.entries["k"].path)

	require.Equal(t, items, onDisk)
	require.Less(t, storedLen*4, int64(len(items)))
	require.Equal(t, before.CurrentDiskUsageBytes+storedLen, common.GetDiskCacheStats().CurrentDiskUsageBytes)

	store.remove(store.entries["k"])
	require.Equal(t, before.CurrentDiskUsageBytes, common.GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestResponsesConversationStoreManyExtendsDecodeAsOneConversation(t *testing.T) {
	for _, onDisk := range []bool{false, true} {
		name := "memory"
		if onDisk {
			name = "disk"
		}
		t.Run(name, func(t *testing.T) {
			if onDisk {
				enableResponsesConversationDiskCache(t, 64)
			}
			store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

			want := `{"n":0}`
			store.create("k0", []byte(want))
			key := "k0"
			for i := 1; i <= 30; i++ {
				item := `{"n":` + strings.Repeat("9", i) + `}`
				nextKey := "k" + strings.Repeat("x", i)
				require.True(t, store.extend(key, nextKey, []byte(item)))
				want += "," + item
				key = nextKey
			}

			requireConversation(t, store, key, want)
			require.Equal(t, int64(len(want)), store.entries[key].rawSize)
			if onDisk {
				storedLen, decoded := readConversationFile(t, store.entries[key].path)
				require.Equal(t, want, decoded)
				require.Equal(t, storedLen, store.entries[key].size)
			}
		})
	}
}

func TestResponsesConversationStoreDiskCorruptFileMisses(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	store.create("k", []byte(`{"a":1}`))
	path := store.entries["k"].path
	require.NoError(t, os.WriteFile(path, []byte("this is not a snappy stream"), 0600))

	requireNoConversation(t, store, "k")
	require.Empty(t, store.entries)
	require.Equal(t, 0, conversationFileCount(t))
	after := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
}
