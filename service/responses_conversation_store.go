package service

import (
	"container/list"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	responsesConversationTTL            = 5 * time.Minute
	responsesConversationMaxBytes       = 16 << 20
	responsesConversationSweepInterval  = time.Minute
	responsesConversationDefaultCacheMB = 256
)

type responsesConversation struct {
	key       string
	data      []byte
	path      string
	size      int64
	expiresAt time.Time
	elem      *list.Element
}

type responsesConversationStore struct {
	mu           sync.Mutex
	ttl          time.Duration
	memoryBudget int64
	maxBytes     int64
	memoryUsed   int64
	entries      map[string]*responsesConversation
	order        *list.List
	now          func() time.Time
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

func (s *responsesConversationStore) sweepLoop() {
	ticker := time.NewTicker(responsesConversationSweepInterval)
	defer ticker.Stop()
	for range ticker.C {
		s.sweep()
	}
}

func (s *responsesConversationStore) sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, c := range s.entries {
		if !now.Before(c.expiresAt) {
			s.remove(c)
		}
	}
}

func (s *responsesConversationStore) load(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.entries[key]
	if !ok {
		return nil, false
	}
	if !s.now().Before(c.expiresAt) {
		s.remove(c)
		return nil, false
	}
	if c.path == "" {
		out := make([]byte, len(c.data))
		copy(out, c.data)
		return out, true
	}
	data, err := common.ReadDiskCacheFile(c.path)
	if err != nil {
		common.SysError("failed to read responses conversation file: " + err.Error())
		s.remove(c)
		return nil, false
	}
	return data, true
}

func (s *responsesConversationStore) create(key string, joinedItems []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.entries[key]; ok {
		s.remove(old)
	}
	size := int64(len(joinedItems))
	if size > s.maxBytes {
		return
	}
	c := &responsesConversation{key: key, size: size, expiresAt: s.now().Add(s.ttl)}
	if common.IsDiskCacheAvailable(size) {
		path, err := common.WriteDiskCacheFile(common.DiskCacheTypeConversation, joinedItems)
		if err == nil {
			c.path = path
			common.IncrementDiskFiles(size)
		} else {
			common.SysError("failed to write responses conversation file: " + err.Error())
		}
	}
	if c.path == "" {
		// NOTE: exact-length copy so the accounted bytes match what is really held.
		c.data = make([]byte, size)
		copy(c.data, joinedItems)
		s.memoryUsed += size
		c.elem = s.order.PushFront(c)
	}
	s.entries[key] = c
	s.evictOverBudget(c)
}

func (s *responsesConversationStore) extend(previousKey, key string, appendedItems []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.entries[previousKey]
	if !ok {
		return false
	}
	if !s.now().Before(c.expiresAt) {
		s.remove(c)
		return false
	}
	separator := int64(0)
	if c.size > 0 && len(appendedItems) > 0 {
		separator = 1
	}
	newSize := c.size + separator + int64(len(appendedItems))
	if newSize > s.maxBytes {
		s.remove(c)
		return false
	}
	if c.path == "" {
		data := make([]byte, 0, newSize)
		data = append(data, c.data...)
		if separator == 1 {
			data = append(data, ',')
		}
		data = append(data, appendedItems...)
		s.memoryUsed += newSize - c.size
		c.data = data
		s.order.MoveToFront(c.elem)
	} else {
		if err := appendConversationFile(c.path, separator == 1, appendedItems); err != nil {
			common.SysError("failed to append responses conversation file: " + err.Error())
			if errors.Is(err, os.ErrNotExist) {
				s.forget(c)
			} else {
				s.remove(c)
			}
			return false
		}
		common.DecrementDiskFiles(c.size)
		common.IncrementDiskFiles(newSize)
	}
	c.size = newSize
	delete(s.entries, previousKey)
	if other, ok := s.entries[key]; ok {
		s.remove(other)
	}
	c.key = key
	c.expiresAt = s.now().Add(s.ttl)
	s.entries[key] = c
	s.evictOverBudget(c)
	return true
}

func (s *responsesConversationStore) keepAlive(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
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

func appendConversationFile(path string, withSeparator bool, appendedItems []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	if withSeparator {
		if _, err := file.Write([]byte{','}); err != nil {
			file.Close()
			return err
		}
	}
	if _, err := file.Write(appendedItems); err != nil {
		file.Close()
		return err
	}
	return file.Close()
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
	}
}

func (s *responsesConversationStore) remove(c *responsesConversation) {
	s.forget(c)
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
