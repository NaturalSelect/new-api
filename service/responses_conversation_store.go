package service

import (
	"bytes"
	"container/list"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/klauspost/compress/snappy"
)

const (
	responsesConversationTTL            = 5 * time.Minute
	responsesConversationMaxBytes       = 16 << 20
	responsesConversationSweepInterval  = time.Minute
	responsesConversationDefaultCacheMB = 256
)

// conversationUpstream names the channel and key that hold a conversation upstream. The key is hashed so it is never cached.
type conversationUpstream struct {
	ChannelID int
	KeyHash   string
}

func (u conversationUpstream) isSet() bool {
	return u != conversationUpstream{}
}

type responsesConversation struct {
	key  string
	data []byte
	path string
	// holder is the upstream the latest turn was sent to, and is unset when that turn did not keep the conversation upstream.
	holder conversationUpstream
	// size is the stored snappy byte count, which the memory budget and disk accounting follow.
	size int64
	// rawSize is the uncompressed byte count, which the single-conversation cap follows.
	rawSize   int64
	expiresAt time.Time
	elem      *list.Element
}

// conversationSnapshot is what a reader keeps of an entry, so it can read the conversation without the store lock.
type conversationSnapshot struct {
	entry  *responsesConversation
	data   []byte
	path   string
	size   int64
	holder conversationUpstream
}

// NOTE: mu guards the index and the byte counts only; compression and file I/O run outside it so one big conversation does not stall the rest.
type responsesConversationStore struct {
	mu           sync.Mutex
	ttl          time.Duration
	memoryBudget int64
	maxBytes     int64
	memoryUsed   int64
	entries      map[string]*responsesConversation
	order        *list.List
	now          func() time.Time
	// dropped holds the entries whose files are still to be deleted, which unlock does once the lock is released.
	dropped []*responsesConversation
}

var (
	responsesConversationStoreInstance *responsesConversationStore
	responsesConversationStoreOnce     sync.Once
)

func getResponsesConversationStore() *responsesConversationStore {
	responsesConversationStoreOnce.Do(func() {
		budgetMB := common.GetEnvOrDefault("RESPONSES_CONVERSATION_CACHE_MB", responsesConversationDefaultCacheMB)
		if budgetMB <= 0 {
			budgetMB = responsesConversationDefaultCacheMB
		}
		store := newResponsesConversationStore(responsesConversationTTL, int64(budgetMB)<<20, responsesConversationMaxBytes)
		go store.sweepLoop()
		responsesConversationStoreInstance = store
	})
	return responsesConversationStoreInstance
}

func newResponsesConversationStore(ttl time.Duration, memoryBudgetBytes, conversationMaxBytes int64) *responsesConversationStore {
	return &responsesConversationStore{
		ttl:          ttl,
		memoryBudget: memoryBudgetBytes,
		maxBytes:     conversationMaxBytes,
		entries:      make(map[string]*responsesConversation),
		order:        list.New(),
		now:          time.Now,
	}
}

// unlock releases the lock and then deletes the files of the entries dropped meanwhile, so no file call runs under the lock.
func (s *responsesConversationStore) unlock() {
	dropped := s.dropped
	s.dropped = nil
	s.mu.Unlock()
	for _, c := range dropped {
		deleteConversationFile(c)
	}
}

func (s *responsesConversationStore) sweepLoop() {
	ticker := time.NewTicker(responsesConversationSweepInterval)
	defer ticker.Stop()
	for range ticker.C {
		s.sweep()
	}
}

func (s *responsesConversationStore) sweep() {
	s.mu.Lock()
	defer s.unlock()
	now := s.now()
	for _, c := range s.entries {
		if !now.Before(c.expiresAt) {
			s.remove(c)
		}
	}
}

func (s *responsesConversationStore) lookup(key string) (conversationSnapshot, bool) {
	s.mu.Lock()
	defer s.unlock()
	c, ok := s.entries[key]
	if !ok {
		return conversationSnapshot{}, false
	}
	if !s.now().Before(c.expiresAt) {
		s.remove(c)
		return conversationSnapshot{}, false
	}
	return conversationSnapshot{entry: c, data: c.data, path: c.path, size: c.size, holder: c.holder}, true
}

func (s *responsesConversationStore) load(key string) ([]byte, conversationUpstream, bool) {
	snapshot, ok := s.lookup(key)
	if !ok {
		return nil, conversationUpstream{}, false
	}
	stored := snapshot.data
	if snapshot.path != "" {
		var err error
		if stored, err = readStoredConversation(snapshot.path, snapshot.size); err != nil {
			// NOTE: A file that is already gone was dropped meanwhile, which is a plain miss.
			if !errors.Is(err, os.ErrNotExist) {
				common.SysError("failed to read responses conversation file: " + err.Error())
			}
			s.dropIfCurrent(key, snapshot.entry)
			return nil, conversationUpstream{}, false
		}
	}
	items, err := decompressConversation(stored)
	if err != nil {
		common.SysError("failed to decompress responses conversation: " + err.Error())
		s.dropIfCurrent(key, snapshot.entry)
		return nil, conversationUpstream{}, false
	}
	return items, snapshot.holder, true
}

func (s *responsesConversationStore) create(key string, joinedItems []byte, holder conversationUpstream) {
	c := s.newConversation(joinedItems, holder)
	s.mu.Lock()
	defer s.unlock()
	if c == nil {
		if old, ok := s.entries[key]; ok {
			s.remove(old)
		}
		return
	}
	s.put(key, c)
}

// newConversation stores joinedItems in memory or on disk without touching the index; it returns nil when they cannot be cached.
func (s *responsesConversationStore) newConversation(joinedItems []byte, holder conversationUpstream) *responsesConversation {
	rawSize := int64(len(joinedItems))
	if rawSize > s.maxBytes {
		return nil
	}
	stored, err := compressConversationSegment(joinedItems)
	if err != nil {
		common.SysError("failed to compress responses conversation: " + err.Error())
		return nil
	}
	c := &responsesConversation{holder: holder, size: int64(len(stored)), rawSize: rawSize}
	if common.IsDiskCacheAvailable(c.size) {
		path, err := common.WriteDiskCacheFile(common.DiskCacheTypeConversation, stored)
		if err == nil {
			c.path = path
			common.IncrementDiskFiles(c.size)
		} else {
			common.SysError("failed to write responses conversation file: " + err.Error())
		}
	}
	if c.path == "" {
		// NOTE: exact-length copy so the accounted bytes match what is really held.
		c.data = make([]byte, c.size)
		copy(c.data, stored)
	}
	return c
}

// extend appends items to the conversation behind previousKey and re-keys it, so a response can be continued only once.
func (s *responsesConversationStore) extend(previousKey, key string, appendedItems []byte, holder conversationUpstream) bool {
	c, ok := s.take(previousKey)
	if !ok {
		return false
	}
	segmentItems := appendedItems
	if c.rawSize > 0 && len(appendedItems) > 0 {
		segmentItems = append([]byte{','}, appendedItems...)
	}
	newRawSize := c.rawSize + int64(len(segmentItems))
	if newRawSize > s.maxBytes {
		deleteConversationFile(c)
		return false
	}
	segment, err := compressConversationSegment(segmentItems)
	if err != nil {
		common.SysError("failed to compress responses conversation: " + err.Error())
		deleteConversationFile(c)
		return false
	}
	newSize := c.size + int64(len(segment))
	if c.path == "" {
		data := make([]byte, 0, newSize)
		data = append(data, c.data...)
		data = append(data, segment...)
		c.data = data
	} else {
		if err := appendConversationFile(c.path, segment); err != nil {
			common.SysError("failed to append responses conversation file: " + err.Error())
			deleteConversationFile(c)
			return false
		}
		common.DecrementDiskFiles(c.size)
		common.IncrementDiskFiles(newSize)
	}
	c.size = newSize
	c.rawSize = newRawSize
	c.holder = holder
	s.mu.Lock()
	defer s.unlock()
	s.put(key, c)
	return true
}

// take hands the live entry of key to the caller and removes it from the store, so the caller alone can rewrite it.
func (s *responsesConversationStore) take(key string) (*responsesConversation, bool) {
	s.mu.Lock()
	defer s.unlock()
	c, ok := s.entries[key]
	if !ok {
		return nil, false
	}
	if !s.now().Before(c.expiresAt) {
		s.remove(c)
		return nil, false
	}
	s.forget(c)
	return c, true
}

// put makes c the entry of key, replacing the one that held it, and evicts what the memory budget no longer fits.
func (s *responsesConversationStore) put(key string, c *responsesConversation) {
	if other, ok := s.entries[key]; ok {
		s.remove(other)
	}
	c.key = key
	c.expiresAt = s.now().Add(s.ttl)
	if c.path == "" {
		s.memoryUsed += c.size
		c.elem = s.order.PushFront(c)
	}
	s.entries[key] = c
	s.evictOverBudget(c)
}

// dropIfCurrent removes c unless the key already holds another entry, which a reader that failed on c must not touch.
func (s *responsesConversationStore) dropIfCurrent(key string, c *responsesConversation) {
	s.mu.Lock()
	defer s.unlock()
	if s.entries[key] == c {
		s.remove(c)
	}
}

func (s *responsesConversationStore) keepAlive(key string) {
	s.mu.Lock()
	defer s.unlock()
	c, ok := s.entries[key]
	if !ok {
		return
	}
	now := s.now()
	if !now.Before(c.expiresAt) {
		return
	}
	c.expiresAt = now.Add(s.ttl)
	if c.elem != nil {
		s.order.MoveToFront(c.elem)
	}
}

// NOTE: Only the first size bytes are read, because an extend may be appending to the file and a half-written segment would not decode.
func readStoredConversation(path string, size int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stored := make([]byte, size)
	if _, err := io.ReadFull(file, stored); err != nil {
		return nil, err
	}
	return stored, nil
}

func appendConversationFile(path string, segment []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	if _, err := file.Write(segment); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// NOTE: Every append is its own snappy stream and concatenated streams decode as one, so extend never touches history.
func compressConversationSegment(items []byte) ([]byte, error) {
	if len(items) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	writer := snappy.NewBufferedWriter(&buf)
	if _, err := writer.Write(items); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressConversation(stored []byte) ([]byte, error) {
	return io.ReadAll(snappy.NewReader(bytes.NewReader(stored)))
}

func (s *responsesConversationStore) evictOverBudget(keep *responsesConversation) {
	for e := s.order.Back(); e != nil && s.memoryUsed > s.memoryBudget; {
		prev := e.Prev()
		if c := e.Value.(*responsesConversation); c != keep {
			s.remove(c)
		}
		e = prev
	}
}

func (s *responsesConversationStore) forget(c *responsesConversation) {
	delete(s.entries, c.key)
	if c.elem != nil {
		s.order.Remove(c.elem)
		s.memoryUsed -= c.size
		c.elem = nil
	}
}

func (s *responsesConversationStore) remove(c *responsesConversation) {
	s.forget(c)
	if c.path != "" {
		s.dropped = append(s.dropped, c)
	}
}

func deleteConversationFile(c *responsesConversation) {
	if c.path == "" {
		return
	}
	// NOTE: a file already deleted by CleanupOldDiskCacheFiles was decremented there, so do not decrement twice.
	err := common.RemoveDiskCacheFile(c.path)
	if err == nil {
		common.DecrementDiskFiles(c.size)
	} else if !errors.Is(err, os.ErrNotExist) {
		common.SysError("failed to remove responses conversation file: " + err.Error())
	}
}
