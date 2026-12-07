package stream

import (
	"fmt"
	"sync"
	"sync/atomic"

	lru "github.com/hashicorp/golang-lru/v2"
)

// ChunkSize is 1 MiB (1048576 bytes), the maximum aligned block supported by Telegram's upload.getFile.
const ChunkSize int64 = 1048576

// ChunkKey uniquely identifies a 1 MiB Telegram file chunk within a channel message.
type ChunkKey struct {
	ChannelID int64
	MsgID     int
	Index     int64
}

func (k ChunkKey) String() string {
	return fmt.Sprintf("%d:%d:%d", k.ChannelID, k.MsgID, k.Index)
}

// BufferPool recycles 1 MiB byte slices used during transient MTProto streaming.
type BufferPool struct {
	pool sync.Pool
}

// NewBufferPool initializes a sync.Pool for ChunkSize buffers.
func NewBufferPool() *BufferPool {
	return &BufferPool{
		pool: sync.Pool{
			New: func() any {
				buf := make([]byte, ChunkSize)
				return &buf
			},
		},
	}
}

// Get retrieves a ChunkSize buffer from the pool.
func (p *BufferPool) Get() *[]byte {
	return p.pool.Get().(*[]byte)
}

// Put returns a buffer to the pool if its capacity matches ChunkSize.
func (p *BufferPool) Put(b *[]byte) {
	if b == nil || cap(*b) < int(ChunkSize) {
		return
	}
	*b = (*b)[:ChunkSize]
	p.pool.Put(b)
}

// ChunkCache is a bounded in-memory LRU cache storing immutable 1 MiB chunks.
type ChunkCache struct {
	mu     sync.RWMutex
	lru    *lru.Cache[ChunkKey, []byte]
	capMB  int
	hits   atomic.Int64
	misses atomic.Int64
}

// NewChunkCache constructs a ChunkCache capped to maxMB megabytes (0 disables caching).
func NewChunkCache(maxMB int) *ChunkCache {
	c := &ChunkCache{}
	c.Resize(maxMB)
	return c
}

// Resize updates the bounded cache capacity in MB at runtime.
func (c *ChunkCache) Resize(maxMB int) {
	if c == nil {
		return
	}
	if maxMB < 0 {
		maxMB = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if maxMB == 0 {
		c.lru = nil
		c.capMB = 0
		return
	}
	if c.lru != nil && c.capMB == maxMB {
		return
	}
	if c.lru != nil {
		c.lru.Resize(maxMB)
		c.capMB = maxMB
		return
	}
	if cache, err := lru.New[ChunkKey, []byte](maxMB); err == nil {
		c.lru = cache
		c.capMB = maxMB
	}
}

// Stats returns current cached entries, configured capacity in MB, hits, and misses.
func (c *ChunkCache) Stats() (entries int, capacityMB int, hits, misses int64) {
	if c == nil {
		return 0, 0, 0, 0
	}
	c.mu.RLock()
	if c.lru != nil {
		entries = c.lru.Len()
	}
	capacityMB = c.capMB
	c.mu.RUnlock()
	return entries, capacityMB, c.hits.Load(), c.misses.Load()
}

// Get returns a cached chunk slice if present. Callers must treat the returned slice as read-only.
func (c *ChunkCache) Get(key ChunkKey) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	cache := c.lru
	c.mu.RUnlock()
	if cache == nil {
		c.misses.Add(1)
		return nil, false
	}
	v, ok := cache.Get(key)
	if ok {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
	return v, ok
}

// Add inserts an immutable copy of data into the cache.
func (c *ChunkCache) Add(key ChunkKey, data []byte) {
	if c == nil || len(data) == 0 {
		return
	}
	c.mu.RLock()
	cache := c.lru
	c.mu.RUnlock()
	if cache == nil {
		return
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	cache.Add(key, copied)
}
