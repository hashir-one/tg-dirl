package stream

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"

	"tg-dirl/internal/config"
	tginternal "tg-dirl/internal/tg"
)

type mockChunkFetcher struct {
	fileSize int64

	mu             sync.Mutex
	requested      []int64
	activeWorker   string
	failFileRefOn  int64
	fileRefFailed  bool
	floodWaitOn    int64
	floodTriggered bool
	cooldowns      map[string]time.Duration
	refreshes      atomic.Int32
	failMetaWorker string
}

func deterministicByte(offset int64) byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(offset/8))
	// Mix bits deterministically so repeating offsets across >2GB never collide trivially.
	x := uint64(offset)*0x9e3779b97f4a7c15 ^ (uint64(offset) >> 17)
	return byte(x ^ uint64(b[offset%8]))
}

func expectedSlice(start, end int64) []byte {
	out := make([]byte, (end-start)+1)
	for i := range out {
		out[i] = deterministicByte(start + int64(i))
	}
	return out
}

func (m *mockChunkFetcher) AcquireStreamWorker(_ context.Context, _ int64, exclude map[string]bool) (string, func(), error) {
	candidates := []string{"user-1", "user-2"}
	for _, id := range candidates {
		if exclude != nil && exclude[id] {
			continue
		}
		return id, func() {}, nil
	}
	return "", nil, errors.New("no workers left")
}

func (m *mockChunkFetcher) FetchChunk(_ context.Context, workerID string, meta *tginternal.FileMeta, chunkIdx int64, dst []byte) (int, error) {
	m.mu.Lock()
	m.requested = append(m.requested, chunkIdx)
	if m.failFileRefOn >= 0 && chunkIdx == m.failFileRefOn && !m.fileRefFailed {
		m.fileRefFailed = true
		m.mu.Unlock()
		return 0, tgerr.New(400, "FILE_REFERENCE_EXPIRED")
	}
	if m.floodWaitOn >= 0 && chunkIdx == m.floodWaitOn && !m.floodTriggered && workerID == "user-1" {
		m.floodTriggered = true
		m.mu.Unlock()
		return 0, tgerr.New(420, "FLOOD_WAIT_10")
	}
	m.mu.Unlock()

	start := chunkIdx * ChunkSize
	if start >= meta.Size {
		return 0, nil
	}
	n := ChunkSize
	if start+n > meta.Size {
		n = meta.Size - start
	}
	for i := int64(0); i < n; i++ {
		dst[i] = deterministicByte(start + i)
	}
	return int(n), nil
}

func (m *mockChunkFetcher) MetaForWorker(_ context.Context, msgID int, workerID string) (*tginternal.FileMeta, error) {
	if m.failMetaWorker != "" && workerID == m.failMetaWorker {
		return nil, tginternal.ErrMessageNotFound
	}
	return &tginternal.FileMeta{
		MsgID:    msgID,
		Size:     m.fileSize,
		FileName: "large.mkv",
	}, nil
}

func (m *mockChunkFetcher) RefreshMeta(_ context.Context, msgID int, _ string) (*tginternal.FileMeta, error) {
	m.refreshes.Add(1)
	return &tginternal.FileMeta{
		MsgID:    msgID,
		Size:     m.fileSize,
		FileName: "large.mkv",
	}, nil
}

func (m *mockChunkFetcher) MarkWorkerCooldown(workerID string, d time.Duration) {
	m.mu.Lock()
	if m.cooldowns == nil {
		m.cooldowns = make(map[string]time.Duration)
	}
	m.cooldowns[workerID] = d
	m.mu.Unlock()
}

func TestStreamRangeAbove2GBAndNoOverfetch(t *testing.T) {
	// Virtual 3.5 GiB + 12345 byte file
	const totalSize int64 = 3*1024*1024*1024 + 512*1024*1024 + 12345
	fetcher := &mockChunkFetcher{
		fileSize:      totalSize,
		failFileRefOn: -1,
		floodWaitOn:   -1,
	}
	cfg := &config.Config{
		StreamPrefetchChunks: 4,
		ChunkCacheMB:         8,
	}
	s := NewStreamer(cfg, zap.NewNop(), fetcher)

	// Crosses 2 GiB boundary and multiple 1 MiB chunks with unaligned start & end.
	const twoGiB int64 = 2 * 1024 * 1024 * 1024
	start := twoGiB - 12345
	end := twoGiB + 3*ChunkSize + 7777

	var out bytes.Buffer
	written, err := s.StreamRange(context.Background(), &out, &tginternal.FileMeta{
		MsgID: 101,
		Size:  totalSize,
	}, start, end)
	if err != nil {
		t.Fatalf("StreamRange failed: %v", err)
	}

	wantLen := (end - start) + 1
	if written != wantLen || int64(out.Len()) != wantLen {
		t.Fatalf("length mismatch: written=%d buf=%d want=%d", written, out.Len(), wantLen)
	}
	if !bytes.Equal(out.Bytes(), expectedSlice(start, end)) {
		t.Fatal("streamed bytes above 2GB do not match expected payload")
	}

	firstChunk := start / ChunkSize
	lastChunk := end / ChunkSize
	for _, idx := range fetcher.requested {
		if idx < firstChunk || idx > lastChunk {
			t.Fatalf("over-fetched chunk %d outside [%d, %d]", idx, firstChunk, lastChunk)
		}
	}
}

func TestStreamRangeEOFPartialChunkAndRecovery(t *testing.T) {
	const totalSize int64 = 3*ChunkSize + 54321
	fetcher := &mockChunkFetcher{
		fileSize:      totalSize,
		failFileRefOn: 1,
		floodWaitOn:   2,
	}
	cfg := &config.Config{
		StreamPrefetchChunks: 3,
		ChunkCacheMB:         0, // exercise pooled zero-cache path too
	}
	s := NewStreamer(cfg, zap.NewNop(), fetcher)

	start := int64(100)
	end := totalSize - 1
	var out bytes.Buffer
	written, err := s.StreamRange(context.Background(), &out, &tginternal.FileMeta{
		MsgID: 202,
		Size:  totalSize,
	}, start, end)
	if err != nil {
		t.Fatalf("StreamRange failed: %v", err)
	}
	if written != (end-start)+1 {
		t.Fatalf("written=%d want=%d", written, (end-start)+1)
	}
	if !bytes.Equal(out.Bytes(), expectedSlice(start, end)) {
		t.Fatal("EOF range bytes mismatch")
	}
	if fetcher.refreshes.Load() != 1 {
		t.Fatalf("expected 1 FILE_REFERENCE_EXPIRED refresh, got %d", fetcher.refreshes.Load())
	}
	if fetcher.cooldowns["user-1"] != 10*time.Second {
		t.Fatalf("expected user-1 cooldown 10s after FLOOD_WAIT, got %v", fetcher.cooldowns["user-1"])
	}
}

func TestStreamRangeMetaFailoverToUserWorker(t *testing.T) {
	const totalSize int64 = ChunkSize + 1234
	fetcher := &mockChunkFetcher{
		fileSize:       totalSize,
		failFileRefOn:  -1,
		floodWaitOn:    -1,
		failMetaWorker: "user-1",
	}
	cfg := &config.Config{
		StreamPrefetchChunks: 2,
		ChunkCacheMB:         4,
	}
	s := NewStreamer(cfg, zap.NewNop(), fetcher)

	var out bytes.Buffer
	written, err := s.StreamRange(context.Background(), &out, &tginternal.FileMeta{
		MsgID: 303,
		Size:  totalSize,
	}, 0, totalSize-1)
	if err != nil {
		t.Fatalf("expected failover when MetaForWorker fails on user-1, got err=%v", err)
	}
	if written != totalSize || !bytes.Equal(out.Bytes(), expectedSlice(0, totalSize-1)) {
		t.Fatalf("failover streamed wrong payload: written=%d want=%d", written, totalSize)
	}
	if fetcher.cooldowns["user-1"] != 30*time.Second {
		t.Fatalf("expected user-1 cooldown 30s after meta failure, got %v", fetcher.cooldowns["user-1"])
	}
}

func TestStreamRangeFloodWaitSleepsInlineWhenAlternateCannotResolveMeta(t *testing.T) {
	const totalSize int64 = 2*ChunkSize + 512
	fetcher := &mockChunkFetcher{
		fileSize:       totalSize,
		failFileRefOn:  -1,
		floodWaitOn:    1,
		failMetaWorker: "user-2",
	}
	cfg := &config.Config{
		StreamPrefetchChunks: 2,
		ChunkCacheMB:         0,
	}

	// 4 consecutive FLOOD_PREMIUM_WAIT_0 waits (mapped to 500ms each) would have crashed with floodSleeps < 3;
	// verify repeated short flood waits + NoteFloodWait pacing deliver 100% of bytes cleanly.
	wrapped := &floodMultiFetcher{mockChunkFetcher: fetcher, failCount: 4}
	s := NewStreamer(cfg, zap.NewNop(), wrapped)

	var out bytes.Buffer
	written, err := s.StreamRange(context.Background(), &out, &tginternal.FileMeta{
		MsgID: 404,
		Size:  totalSize,
	}, 0, totalSize-1)
	if err != nil {
		t.Fatalf("expected inline sleep on user-1 to survive 4 consecutive FLOOD_PREMIUM_WAITs, got %v", err)
	}
	if written != totalSize || !bytes.Equal(out.Bytes(), expectedSlice(0, totalSize-1)) {
		t.Fatalf("bytes mismatch: written=%d want=%d", written, totalSize)
	}
	if !wrapped.notedFlood {
		t.Fatalf("expected NoteFloodWait to pace worker across chunk goroutines")
	}
}

type floodMultiFetcher struct {
	*mockChunkFetcher
	hits       int
	failCount  int
	notedFlood bool
}

func (f *floodMultiFetcher) NoteFloodWait(_ string, _ time.Duration) {
	f.mu.Lock()
	f.notedFlood = true
	f.mu.Unlock()
}

func (f *floodMultiFetcher) FetchChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, chunkIdx int64, dst []byte) (int, error) {
	f.mu.Lock()
	if f.floodWaitOn >= 0 && chunkIdx == f.floodWaitOn && f.hits < f.failCount && workerID == "user-1" {
		f.hits++
		f.mu.Unlock()
		return 0, tgerr.New(420, "FLOOD_PREMIUM_WAIT_0")
	}
	f.mu.Unlock()
	return f.mockChunkFetcher.FetchChunk(ctx, workerID, meta, chunkIdx, dst)
}

type subChunkMockFetcher struct {
	*mockChunkFetcher
	subCalls int
	fullHits int
}

func (s *subChunkMockFetcher) FetchChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, chunkIdx int64, dst []byte) (int, error) {
	s.mu.Lock()
	s.fullHits++
	s.mu.Unlock()
	return s.mockChunkFetcher.FetchChunk(ctx, workerID, meta, chunkIdx, dst)
}

func (s *subChunkMockFetcher) FetchSubChunk(_ context.Context, _ string, meta *tginternal.FileMeta, offset int64, limit int, dst []byte) (int, error) {
	s.mu.Lock()
	s.subCalls++
	s.mu.Unlock()
	n := int64(limit)
	if offset+n > meta.Size {
		n = meta.Size - offset
	}
	for i := int64(0); i < n; i++ {
		dst[i] = deterministicByte(offset + i)
	}
	return int(n), nil
}

func TestStreamRangeSubChunkFastPathForSmallProbes(t *testing.T) {
	const totalSize int64 = 4 * ChunkSize
	base := &mockChunkFetcher{fileSize: totalSize, failFileRefOn: -1, floodWaitOn: -1}
	sf := &subChunkMockFetcher{mockChunkFetcher: base}
	s := NewStreamer(&config.Config{StreamPrefetchChunks: 3, ChunkCacheMB: 8}, zap.NewNop(), sf)

	var out bytes.Buffer
	written, err := s.StreamRange(context.Background(), &out, &tginternal.FileMeta{
		MsgID: 777,
		Size:  totalSize,
	}, 1024, 65535)
	if err != nil {
		t.Fatalf("sub-chunk StreamRange failed: %v", err)
	}
	if written != 65536-1024 || !bytes.Equal(out.Bytes(), expectedSlice(1024, 65535)) {
		t.Fatalf("sub-chunk payload mismatch: written=%d", written)
	}
	if sf.subCalls != 1 || sf.fullHits != 0 {
		t.Fatalf("expected 1 sub-chunk fetch and 0 full-chunk fetches, got sub=%d full=%d", sf.subCalls, sf.fullHits)
	}
}

func TestChunkCacheAndBufferPoolRace(t *testing.T) {
	bp := NewBufferPool()
	bufPtr := bp.Get()
	if bufPtr == nil || len(*bufPtr) != int(ChunkSize) {
		t.Fatalf("unexpected BufferPool buffer len")
	}
	bp.Put(bufPtr)

	cc := NewChunkCache(2)
	k1 := ChunkKey{ChannelID: -1001, MsgID: 10, Index: 0}
	cc.Add(k1, []byte("chunk-zero-bytes"))
	got, ok := cc.Get(k1)
	if !ok || string(got) != "chunk-zero-bytes" {
		t.Fatalf("expected cached chunk-zero-bytes, got %q ok=%v", string(got), ok)
	}
	_, _ = cc.Get(ChunkKey{ChannelID: -1001, MsgID: 10, Index: 99})

	entries, capMB, hits, misses := cc.Stats()
	if entries != 1 || capMB != 2 || hits != 1 || misses != 1 {
		t.Fatalf("unexpected cache stats: entries=%d cap=%d hits=%d misses=%d", entries, capMB, hits, misses)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := ChunkKey{ChannelID: -1002, MsgID: 20, Index: int64(id)}
			cc.Add(key, []byte("concurrent-chunk"))
			_, _ = cc.Get(key)
			_, _, _, _ = cc.Stats()
			p := bp.Get()
			bp.Put(p)
		}(g)
	}
	wg.Wait()

	cc.Resize(4)
	cc.Resize(0)
	if _, hit := cc.Get(k1); hit {
		t.Fatal("expected cache miss after Resize(0) clears LRU")
	}
}

