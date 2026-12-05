package service

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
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
	got, _, ok := store.load(key)
	require.True(t, ok, "expected %q to load", key)
	require.Equal(t, want, string(got))
}

func requireNoConversation(t *testing.T, store *responsesConversationStore, key string) {
	t.Helper()
	_, _, ok := store.load(key)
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
	store.create("k", input, conversationUpstream{})
	input[0] = 'X'
	requireConversation(t, store, "k", `{"a":1},{"a":2}`)

	got, _, _ := store.load("k")
	got[0] = 'Y'
	requireConversation(t, store, "k", `{"a":1},{"a":2}`)
}

func TestResponsesConversationStoreKeepsTheLatestHolder(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)
	first := conversationUpstream{ChannelID: 1, KeyHash: "a"}
	second := conversationUpstream{ChannelID: 2, KeyHash: "b"}

	store.create("k1", []byte(`{"a":1}`), first)
	_, holder, ok := store.load("k1")
	require.True(t, ok)
	require.Equal(t, first, holder)
	require.True(t, holder.isSet())

	require.True(t, store.extend("k1", "k2", []byte(`{"b":2}`), second))
	_, holder, _ = store.load("k2")
	require.Equal(t, second, holder)

	require.True(t, store.extend("k2", "k3", []byte(`{"c":3}`), conversationUpstream{}))
	_, holder, _ = store.load("k3")
	require.False(t, holder.isSet(), "a turn that was not kept upstream clears the holder")
}

func TestResponsesConversationStoreMemoryExtend(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	require.False(t, store.extend("missing", "next", []byte(`{"b":1}`), conversationUpstream{}))
	requireNoConversation(t, store, "next")

	store.create("k1", []byte(`{"a":1}`), conversationUpstream{})
	require.True(t, store.extend("k1", "k2", []byte(`{"b":2},{"c":3}`), conversationUpstream{}))
	requireNoConversation(t, store, "k1")
	requireConversation(t, store, "k2", `{"a":1},{"b":2},{"c":3}`)
	require.Equal(t, segmentLen(t, `{"a":1}`)+segmentLen(t, `,{"b":2},{"c":3}`), store.memoryUsed)

	require.True(t, store.extend("k2", "k3", nil, conversationUpstream{}))
	requireConversation(t, store, "k3", `{"a":1},{"b":2},{"c":3}`)

	store.create("empty", nil, conversationUpstream{})
	require.True(t, store.extend("empty", "first", []byte(`{"a":1}`), conversationUpstream{}))
	requireConversation(t, store, "first", `{"a":1}`)
}

func TestResponsesConversationStoreMemoryExpiry(t *testing.T) {
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.create("k", []byte(`{"a":1}`), conversationUpstream{})
	advance(49 * time.Millisecond)
	requireConversation(t, store, "k", `{"a":1}`)
	advance(time.Millisecond)
	requireNoConversation(t, store, "k")
	require.Empty(t, store.entries)
	require.Zero(t, store.memoryUsed)

	store.create("a", []byte(`{"a":1}`), conversationUpstream{})
	store.create("b", []byte(`{"b":1}`), conversationUpstream{})
	advance(25 * time.Millisecond)
	store.create("c", []byte(`{"c":1}`), conversationUpstream{})
	advance(25 * time.Millisecond)
	store.sweep()
	require.Len(t, store.entries, 1)
	requireConversation(t, store, "c", `{"c":1}`)
	require.Equal(t, segmentLen(t, `{"c":1}`), store.memoryUsed)

	store.create("old", []byte(`{"o":1}`), conversationUpstream{})
	advance(50 * time.Millisecond)
	require.False(t, store.extend("old", "new", []byte(`{"n":1}`), conversationUpstream{}))
	requireNoConversation(t, store, "new")
}

func TestResponsesConversationStoreMemoryKeepAlive(t *testing.T) {
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.keepAlive("missing")
	requireNoConversation(t, store, "missing")

	store.create("k", []byte(`{"a":1}`), conversationUpstream{})
	advance(40 * time.Millisecond)
	store.keepAlive("k")
	advance(40 * time.Millisecond)
	requireConversation(t, store, "k", `{"a":1}`)
	advance(10 * time.Millisecond)
	requireNoConversation(t, store, "k")

	store.create("gone", []byte(`{"a":1}`), conversationUpstream{})
	advance(50 * time.Millisecond)
	store.keepAlive("gone")
	requireNoConversation(t, store, "gone")
}

func TestResponsesConversationStoreMemoryBudgetEvictsLeastRecentlyUsed(t *testing.T) {
	full := segmentLen(t, "0123456789")
	store, _ := newTestResponsesConversationStore(time.Minute, 3*full, 100)

	store.create("a", []byte("0123456789"), conversationUpstream{})
	store.create("b", []byte("0123456789"), conversationUpstream{})
	store.create("c", []byte("0123456789"), conversationUpstream{})
	store.keepAlive("a")
	store.create("d", []byte("0123456789"), conversationUpstream{})

	requireNoConversation(t, store, "b")
	requireConversation(t, store, "a", "0123456789")
	requireConversation(t, store, "c", "0123456789")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, 3*full, store.memoryUsed)

	require.True(t, store.extend("a", "a2", []byte("01234"), conversationUpstream{}))
	requireNoConversation(t, store, "c")
	requireConversation(t, store, "a2", "0123456789,01234")
	requireConversation(t, store, "d", "0123456789")
	require.Equal(t, 2*full+segmentLen(t, ",01234"), store.memoryUsed)
}

func TestResponsesConversationStoreMemoryBudgetKeepsJustWritten(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, segmentLen(t, "0123")+1, 100)

	store.create("small", []byte("0123"), conversationUpstream{})
	store.create("big", []byte("0123456789012345678901234"), conversationUpstream{})

	requireNoConversation(t, store, "small")
	requireConversation(t, store, "big", "0123456789012345678901234")
	require.Equal(t, segmentLen(t, "0123456789012345678901234"), store.memoryUsed)
}

func TestResponsesConversationStoreMemoryCap(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 20)

	store.create("big", []byte("012345678901234567890"), conversationUpstream{})
	requireNoConversation(t, store, "big")
	require.Zero(t, store.memoryUsed)

	store.create("k", []byte("0123456789"), conversationUpstream{})
	store.create("k", []byte("012345678901234567890"), conversationUpstream{})
	requireNoConversation(t, store, "k")
	require.Zero(t, store.memoryUsed)

	store.create("p", []byte("0123456789"), conversationUpstream{})
	require.False(t, store.extend("p", "q", []byte("0123456789"), conversationUpstream{}))
	requireNoConversation(t, store, "p")
	requireNoConversation(t, store, "q")
	require.Empty(t, store.entries)
	require.Zero(t, store.memoryUsed)

	store.create("exact", []byte("0123456789"), conversationUpstream{})
	require.True(t, store.extend("exact", "exact2", []byte("012345678"), conversationUpstream{}))
	requireConversation(t, store, "exact2", "0123456789,012345678")
}

func TestResponsesConversationStoreDiskCreateLoad(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	data := `{"a":1},{"a":2}`
	store.create("k", []byte(data), conversationUpstream{})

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

	store.create("k", []byte(`{"b":1}`), conversationUpstream{})
	require.Equal(t, 1, conversationFileCount(t))
	requireConversation(t, store, "k", `{"b":1}`)
	require.Equal(t, before.CurrentDiskUsageBytes+segmentLen(t, `{"b":1}`), common.GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestResponsesConversationStoreDiskExtend(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	store.create("k1", []byte(`{"a":1}`), conversationUpstream{})
	path := store.entries["k1"].path

	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, MaxSizeMB: 0, Path: common.GetDiskCachePath()})
	require.True(t, store.extend("k1", "k2", []byte(`{"b":2}`), conversationUpstream{}))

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

	require.True(t, store.extend("k2", "k3", nil, conversationUpstream{}))
	requireConversation(t, store, "k3", `{"a":1},{"b":2}`)

	require.False(t, store.extend("missing", "k4", []byte(`{"c":3}`), conversationUpstream{}))
}

func TestResponsesConversationStoreDiskExtendEmptyBlob(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	store.create("empty", nil, conversationUpstream{})
	require.NotEmpty(t, store.entries["empty"].path)
	require.True(t, store.extend("empty", "first", []byte(`{"a":1}`), conversationUpstream{}))
	requireConversation(t, store, "first", `{"a":1}`)
	require.True(t, store.extend("first", "second", []byte(`{"b":2}`), conversationUpstream{}))
	requireConversation(t, store, "second", `{"a":1},{"b":2}`)
	onDiskLen, _ := readConversationFile(t, store.entries["second"].path)
	require.Equal(t, before.CurrentDiskUsageBytes+onDiskLen, common.GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestResponsesConversationStoreDiskExpiryDeletesFile(t *testing.T) {
	enableResponsesConversationDiskCache(t, 64)
	before := common.GetDiskCacheStats()
	store, advance := newTestResponsesConversationStore(50*time.Millisecond, 1<<20, 1<<20)

	store.create("loaded", []byte(`{"a":1}`), conversationUpstream{})
	store.create("swept", []byte(`{"b":2}`), conversationUpstream{})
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

	store.create("big", []byte("012345678901234567890"), conversationUpstream{})
	require.Equal(t, 0, conversationFileCount(t))

	store.create("p", []byte("0123456789"), conversationUpstream{})
	require.Equal(t, 1, conversationFileCount(t))
	require.False(t, store.extend("p", "q", []byte("0123456789"), conversationUpstream{}))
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
	store.create("loaded", data, conversationUpstream{})
	store.create("extended", data, conversationUpstream{})
	for _, key := range []string{"loaded", "extended"} {
		require.NoError(t, os.Remove(store.entries[key].path))
		common.DecrementDiskFiles(store.entries[key].size)
	}
	afterCleanup := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, afterCleanup.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, afterCleanup.ActiveDiskFiles)

	requireNoConversation(t, store, "loaded")
	require.False(t, store.extend("extended", "extended2", []byte(`{"b":2}`), conversationUpstream{}))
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
	store.create("k", data, conversationUpstream{})

	c := store.entries["k"]
	require.Empty(t, c.path)
	require.Greater(t, c.size, int64(1<<20))
	require.Equal(t, c.size, store.memoryUsed)
	require.Equal(t, 0, conversationFileCount(t))
	got, _, ok := store.load("k")
	require.True(t, ok)
	require.Equal(t, data, got)
	require.Equal(t, before.CurrentDiskUsageBytes, common.GetDiskCacheStats().CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, common.GetDiskCacheStats().ActiveDiskFiles)
}

func TestResponsesConversationStoreMemoryCompressesRepetitiveItems(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)

	items := strings.Repeat(`{"type":"message","role":"user","content":"the same words again"},`, 2000)
	items = strings.TrimSuffix(items, ",")
	store.create("k", []byte(items), conversationUpstream{})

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
	store.create("k", []byte(items), conversationUpstream{})
	storedLen, onDisk := readConversationFile(t, store.entries["k"].path)

	require.Equal(t, items, onDisk)
	require.Less(t, storedLen*4, int64(len(items)))
	require.Equal(t, before.CurrentDiskUsageBytes+storedLen, common.GetDiskCacheStats().CurrentDiskUsageBytes)

	store.mu.Lock()
	store.remove(store.entries["k"])
	store.unlock()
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
			store.create("k0", []byte(want), conversationUpstream{})
			key := "k0"
			for i := 1; i <= 30; i++ {
				item := `{"n":` + strings.Repeat("9", i) + `}`
				nextKey := "k" + strings.Repeat("x", i)
				require.True(t, store.extend(key, nextKey, []byte(item), conversationUpstream{}))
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

	store.create("k", []byte(`{"a":1}`), conversationUpstream{})
	path := store.entries["k"].path
	require.NoError(t, os.WriteFile(path, []byte("this is not a snappy stream"), 0600))

	requireNoConversation(t, store, "k")
	require.Empty(t, store.entries)
	require.Equal(t, 0, conversationFileCount(t))
	after := common.GetDiskCacheStats()
	require.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	require.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
}

func forEachConversationBackend(t *testing.T, run func(t *testing.T)) {
	t.Helper()
	t.Run("memory", run)
	t.Run("disk", func(t *testing.T) {
		enableResponsesConversationDiskCache(t, 64)
		run(t)
	})
}

func TestResponsesConversationStoreOnlyOneExtendWinsAPreviousKey(t *testing.T) {
	forEachConversationBackend(t, func(t *testing.T) {
		store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)
		store.create("k", []byte(`{"a":1}`), conversationUpstream{})

		const contenders = 16
		var winners atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < contenders; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if store.extend("k", "next-"+strconv.Itoa(i), []byte(`{"b":`+strconv.Itoa(i)+`}`), conversationUpstream{}) {
					winners.Add(1)
				}
			}(i)
		}
		wg.Wait()

		require.EqualValues(t, 1, winners.Load())
		require.Len(t, store.entries, 1)
		for key := range store.entries {
			requireConversation(t, store, key, `{"a":1},{"b":`+strings.TrimPrefix(key, "next-")+`}`)
		}
	})
}

func TestResponsesConversationStoreLoadsWhileTheConversationExtends(t *testing.T) {
	forEachConversationBackend(t, func(t *testing.T) {
		store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)
		const steps = 60
		keys := make([]string, steps+1)
		want := make([]string, steps+1)
		want[0] = `{"n":0}`
		for i := range keys {
			keys[i] = "k" + strconv.Itoa(i)
			if i > 0 {
				want[i] = want[i-1] + `,{"n":` + strconv.Itoa(i) + `}`
			}
		}
		store.create(keys[0], []byte(want[0]), conversationUpstream{})

		var latest atomic.Int32
		done := make(chan struct{})
		var readers sync.WaitGroup
		for r := 0; r < 4; r++ {
			readers.Add(1)
			go func() {
				defer readers.Done()
				for {
					select {
					case <-done:
						return
					default:
					}
					// NOTE: The key may have moved on by now, which is a miss; a hit must still be the whole conversation of that key.
					i := latest.Load()
					if got, _, ok := store.load(keys[i]); ok {
						assert.Equal(t, want[i], string(got))
					}
				}
			}()
		}
		for i := 1; i <= steps; i++ {
			require.True(t, store.extend(keys[i-1], keys[i], []byte(`{"n":`+strconv.Itoa(i)+`}`), conversationUpstream{}))
			latest.Store(int32(i))
		}
		close(done)
		readers.Wait()

		requireConversation(t, store, keys[steps], want[steps])
	})
}

func TestResponsesConversationStoreServesManyConversationsAtOnce(t *testing.T) {
	forEachConversationBackend(t, func(t *testing.T) {
		store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				key := "c" + strconv.Itoa(i)
				want := `{"id":` + strconv.Itoa(i) + `}`
				store.create(key, []byte(want), conversationUpstream{})
				for step := 0; step < 10; step++ {
					nextKey := key + "-" + strconv.Itoa(step)
					item := `{"step":` + strconv.Itoa(step) + `}`
					assert.True(t, store.extend(key, nextKey, []byte(item), conversationUpstream{}))
					want += "," + item
					key = nextKey
					got, _, ok := store.load(key)
					assert.True(t, ok)
					assert.Equal(t, want, string(got))
				}
			}(i)
		}
		wg.Wait()
		require.Len(t, store.entries, 16)
	})
}

func TestResponsesConversationStoreDropIfCurrentSparesAReplacement(t *testing.T) {
	store, _ := newTestResponsesConversationStore(time.Minute, 1<<20, 1<<20)
	store.create("k", []byte(`{"a":1}`), conversationUpstream{})
	stale, ok := store.lookup("k")
	require.True(t, ok)
	store.create("k", []byte(`{"b":2}`), conversationUpstream{})

	store.dropIfCurrent("k", stale.entry)
	requireConversation(t, store, "k", `{"b":2}`)

	current, ok := store.lookup("k")
	require.True(t, ok)
	store.dropIfCurrent("k", current.entry)
	requireNoConversation(t, store, "k")
}
