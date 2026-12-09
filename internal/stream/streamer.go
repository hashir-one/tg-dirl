package stream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"tg-dirl/internal/config"
	tginternal "tg-dirl/internal/tg"
)

const (
	writeBufferSize      = 256 * 1024
	maxChunkRetries      = 8
	maxFloodSleepsChunk  = 15
	maxInlineFloodSec    = 30 * time.Second
	minFailoverFloodWait = 1 * time.Second
)

type workerFloodPacer interface {
	NoteFloodWait(workerID string, d time.Duration)
}

const subChunkBlockSize int64 = 262144 // 256 KiB aligned MTProto sub-block for instant small header/cue probes

// SubChunkFetcher is an optional extension allowing aligned sub-block reads (e.g. 256 KiB) for tiny probes.
type SubChunkFetcher interface {
	FetchSubChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, offset int64, limit int, dst []byte) (int, error)
}

// ChunkFetcher retrieves an aligned 1 MiB Telegram file chunk starting at chunkIdx * ChunkSize.
type ChunkFetcher interface {
	AcquireStreamWorker(ctx context.Context, fileSize int64, exclude map[string]bool) (workerID string, release func(), err error)
	MetaForWorker(ctx context.Context, msgID int, workerID string) (*tginternal.FileMeta, error)
	FetchChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, chunkIdx int64, dst []byte) (int, error)
	RefreshMeta(ctx context.Context, msgID int, workerID string) (*tginternal.FileMeta, error)
	MarkWorkerCooldown(workerID string, d time.Duration)
}

// TelegramFetcher implements ChunkFetcher on top of tg.Pool and tg.MediaResolver.
type TelegramFetcher struct {
	pool     *tginternal.Pool
	resolver *tginternal.MediaResolver

	mu      sync.RWMutex
	workers map[string]*tginternal.Worker
}

// NewTelegramFetcher creates a TelegramFetcher backed by pool and resolver.
func NewTelegramFetcher(pool *tginternal.Pool, resolver *tginternal.MediaResolver) *TelegramFetcher {
	return &TelegramFetcher{
		pool:     pool,
		resolver: resolver,
		workers:  make(map[string]*tginternal.Worker),
	}
}

func (f *TelegramFetcher) AcquireStreamWorker(_ context.Context, _ int64, exclude map[string]bool) (string, func(), error) {
	w, err := f.pool.AcquireWorker(exclude)
	if err != nil {
		return "", nil, err
	}
	f.mu.Lock()
	f.workers[w.ID] = w
	f.mu.Unlock()
	return w.ID, w.AcquireStream(), nil
}

func (f *TelegramFetcher) getWorker(id string) (*tginternal.Worker, bool) {
	f.mu.RLock()
	w, ok := f.workers[id]
	f.mu.RUnlock()
	if ok {
		return w, true
	}
	if w, ok := f.pool.WorkerByID(id); ok {
		f.mu.Lock()
		f.workers[id] = w
		f.mu.Unlock()
		return w, true
	}
	return nil, false
}

type ChannelChunkFetcher interface {
	MetaForWorkerInChannel(ctx context.Context, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error)
	RefreshMetaInChannel(ctx context.Context, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error)
}

func (f *TelegramFetcher) MetaForWorker(ctx context.Context, msgID int, workerID string) (*tginternal.FileMeta, error) {
	return f.MetaForWorkerInChannel(ctx, 0, msgID, workerID)
}

func (f *TelegramFetcher) MetaForWorkerInChannel(ctx context.Context, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error) {
	w, ok := f.getWorker(workerID)
	if !ok {
		return nil, tginternal.ErrNoHealthyWorker
	}
	return f.resolver.GetForWorkerInChannel(ctx, channelID, msgID, w)
}

func (f *TelegramFetcher) MarkWorkerCooldown(workerID string, d time.Duration) {
	if w, ok := f.getWorker(workerID); ok {
		w.MarkCooldown(d)
	}
}

func (f *TelegramFetcher) NoteFloodWait(workerID string, d time.Duration) {
	if w, ok := f.getWorker(workerID); ok {
		w.NoteFloodWait(d)
	}
}

func (f *TelegramFetcher) RefreshMeta(ctx context.Context, msgID int, workerID string) (*tginternal.FileMeta, error) {
	return f.RefreshMetaInChannel(ctx, 0, msgID, workerID)
}

func (f *TelegramFetcher) RefreshMetaInChannel(ctx context.Context, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error) {
	w, ok := f.getWorker(workerID)
	if !ok {
		return nil, tginternal.ErrNoHealthyWorker
	}
	return f.resolver.RefreshForWorkerInChannel(ctx, channelID, msgID, w)
}

func (f *TelegramFetcher) FetchChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, chunkIdx int64, dst []byte) (int, error) {
	return f.FetchSubChunk(ctx, workerID, meta, chunkIdx*ChunkSize, int(ChunkSize), dst)
}

func (f *TelegramFetcher) FetchSubChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, offset int64, limit int, dst []byte) (int, error) {
	w, ok := f.getWorker(workerID)
	if !ok {
		return 0, tginternal.ErrNoHealthyWorker
	}
	if err := w.WaitFlood(ctx); err != nil {
		return 0, err
	}
	if err := w.InflightSem.Acquire(ctx, 1); err != nil {
		return 0, err
	}
	defer w.InflightSem.Release(1)

	inv, err := w.FileInvoker(ctx, meta.DCID)
	if err != nil {
		return 0, fmt.Errorf("file dc %d: %w", meta.DCID, err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := tg.NewClient(inv).UploadGetFile(reqCtx, &tg.UploadGetFileRequest{
		CDNSupported: false,
		Location:     meta.Location,
		Offset:       offset,
		Limit:        limit,
	})
	if err != nil {
		return 0, err
	}

	switch res := resp.(type) {
	case *tg.UploadFile:
		n := copy(dst, res.Bytes)
		return n, nil
	case *tg.UploadFileCDNRedirect:
		return 0, fmt.Errorf("unexpected CDN redirect to DC %d despite CDNSupported=false", res.DCID)
	default:
		return 0, fmt.Errorf("unexpected upload.getFile response %T", resp)
	}
}

// Streamer coordinates range-bounded parallel MTProto chunk prefetching with bounded RAM usage.
type Streamer struct {
	cfg     *config.Config
	log     *zap.Logger
	fetcher ChunkFetcher
	pool    *BufferPool
	cache   *ChunkCache
	sf      singleflight.Group

	bwHookMu sync.RWMutex
	onBytes  func(int64)
}

// NewStreamer creates a Streamer using cfg and fetcher.
func NewStreamer(cfg *config.Config, log *zap.Logger, fetcher ChunkFetcher) *Streamer {
	return &Streamer{
		cfg:     cfg,
		log:     log.Named("streamer"),
		fetcher: fetcher,
		pool:    NewBufferPool(),
		cache:   NewChunkCache(cfg.GetChunkCacheMB()),
	}
}

// SetBandwidthHook registers a callback invoked incrementally as chunks flush to HTTP clients.
func (s *Streamer) SetBandwidthHook(fn func(int64)) {
	s.bwHookMu.Lock()
	s.onBytes = fn
	s.bwHookMu.Unlock()
}

// ResizeCache updates the chunk cache capacity live.
func (s *Streamer) ResizeCache(maxMB int) {
	if s.cache != nil {
		s.cache.Resize(maxMB)
	}
}

// CacheStats returns live chunk cache telemetry.
func (s *Streamer) CacheStats() (entries int, capacityMB int, hits, misses int64) {
	if s.cache == nil {
		return 0, 0, 0, 0
	}
	return s.cache.Stats()
}

func (s *Streamer) reportBytes(n int64) {
	if n <= 0 {
		return
	}
	s.bwHookMu.RLock()
	fn := s.onBytes
	s.bwHookMu.RUnlock()
	if fn != nil {
		fn(n)
	}
}

type chunkResult struct {
	data   []byte
	pooled *[]byte
}

type chunkJob struct {
	idx  int64
	done chan struct{}
	res  chunkResult
	err  error
}

type metaHolder struct {
	mu   sync.RWMutex
	meta *tginternal.FileMeta
}

func (m *metaHolder) get() *tginternal.FileMeta {
	m.mu.RLock()
	cur := m.meta
	m.mu.RUnlock()
	return cur
}

func (m *metaHolder) set(next *tginternal.FileMeta) {
	m.mu.Lock()
	m.meta = next
	m.mu.Unlock()
}

type workerHolder struct {
	mu       sync.Mutex
	workerID string
	release  func()
	tried    map[string]bool
	fileSize int64
}

func (wh *workerHolder) current() string {
	wh.mu.Lock()
	id := wh.workerID
	wh.mu.Unlock()
	return id
}

func metaForWorkerWithChannel(ctx context.Context, fetcher ChunkFetcher, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error) {
	if cf, ok := fetcher.(ChannelChunkFetcher); ok && channelID > 0 {
		return cf.MetaForWorkerInChannel(ctx, channelID, msgID, workerID)
	}
	return fetcher.MetaForWorker(ctx, msgID, workerID)
}

func refreshMetaWithChannel(ctx context.Context, fetcher ChunkFetcher, channelID int64, msgID int, workerID string) (*tginternal.FileMeta, error) {
	if cf, ok := fetcher.(ChannelChunkFetcher); ok && channelID > 0 {
		return cf.RefreshMetaInChannel(ctx, channelID, msgID, workerID)
	}
	return fetcher.RefreshMeta(ctx, msgID, workerID)
}

func (wh *workerHolder) failoverWithMeta(
	ctx context.Context,
	fetcher ChunkFetcher,
	channelID int64,
	msgID int,
	failedID string,
	cooldown time.Duration,
) (string, *tginternal.FileMeta, bool) {
	wh.mu.Lock()
	defer wh.mu.Unlock()

	if failedID != "" && wh.workerID != "" && wh.workerID != failedID && !wh.tried[wh.workerID] {
		meta, err := metaForWorkerWithChannel(ctx, fetcher, channelID, msgID, wh.workerID)
		if err == nil {
			return wh.workerID, meta, true
		}
	}

	tried := make(map[string]bool, len(wh.tried)+4)
	for k, v := range wh.tried {
		tried[k] = v
	}
	if failedID != "" {
		tried[failedID] = true
	}

	var nextID string
	var nextRelease func()
	var nextMeta *tginternal.FileMeta
	for attempt := 0; attempt < 4; attempt++ {
		candID, candRelease, err := fetcher.AcquireStreamWorker(ctx, wh.fileSize, tried)
		if err != nil {
			break
		}
		meta, mErr := metaForWorkerWithChannel(ctx, fetcher, channelID, msgID, candID)
		if mErr == nil {
			nextID = candID
			nextRelease = candRelease
			nextMeta = meta
			break
		}
		candRelease()
		fetcher.MarkWorkerCooldown(candID, 30*time.Second)
		tried[candID] = true
	}
	if nextID == "" {
		return "", nil, false
	}

	if failedID != "" {
		fetcher.MarkWorkerCooldown(failedID, cooldown)
		wh.tried[failedID] = true
	}
	if wh.release != nil {
		wh.release()
	}
	wh.workerID = nextID
	wh.release = nextRelease
	return nextID, nextMeta, true
}

func (wh *workerHolder) close() {
	wh.mu.Lock()
	if wh.release != nil {
		wh.release()
		wh.release = nil
	}
	wh.mu.Unlock()
}

// StreamRange streams inclusive byte range [start, end] of meta directly to w.
// It prefetches up to STREAM_PREFETCH_CHUNKS 1 MiB chunks concurrently without reading past end.
func (s *Streamer) StreamRange(ctx context.Context, w io.Writer, meta *tginternal.FileMeta, start, end int64) (int64, error) {
	if meta == nil || meta.Size <= 0 || end < start {
		return 0, nil
	}

	workerID, release, err := s.fetcher.AcquireStreamWorker(ctx, meta.Size, nil)
	if err != nil {
		return 0, err
	}

	wh := &workerHolder{
		workerID: workerID,
		release:  release,
		tried:    make(map[string]bool),
		fileSize: meta.Size,
	}
	defer wh.close()

	workerMeta, err := metaForWorkerWithChannel(ctx, s.fetcher, meta.ChannelID, meta.MsgID, workerID)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return 0, fmt.Errorf("resolve worker file reference: %w", err)
		}
		nextID, nextMeta, ok := wh.failoverWithMeta(ctx, s.fetcher, meta.ChannelID, meta.MsgID, workerID, 30*time.Second)
		if !ok {
			return 0, fmt.Errorf("resolve worker file reference: %w", err)
		}
		s.log.Warn("Worker failed resolving message metadata; failing over",
			zap.Int("msg_id", meta.MsgID),
			zap.String("from_worker", workerID),
			zap.String("to_worker", nextID),
			zap.Error(err),
		)
		workerMeta = nextMeta
	}
	mh := &metaHolder{meta: workerMeta}

	firstChunk := start / ChunkSize
	lastChunk := end / ChunkSize
	lastFileChunk := (meta.Size - 1) / ChunkSize

	// Fast path for tiny bounded probes (<= 256 KiB aligned inside a single sub-block) when uncached:
	// retrieves a 256 KiB MTProto block instead of stalling on a full 1 MiB Telegram read.
	if scf, hasSub := s.fetcher.(SubChunkFetcher); hasSub && firstChunk == lastChunk {
		subIdxStart := start / subChunkBlockSize
		subIdxEnd := end / subChunkBlockSize
		if subIdxStart == subIdxEnd {
			subOffset := subIdxStart * subChunkBlockSize
			key := ChunkKey{ChannelID: curMetaKeyChannel(mh), MsgID: curMetaKeyMsg(mh), Index: firstChunk}
			if _, cachedHit := s.cache.Get(key); !cachedHit {
				if subBytes, subPooled, subErr := s.fetchSubChunkWithRetry(ctx, wh, mh, scf, subOffset, int(subChunkBlockSize)); subErr == nil {
					sliceStart := start - subOffset
					sliceEnd := (end - subOffset) + 1
					if sliceStart >= 0 && sliceEnd <= int64(len(subBytes)) && sliceEnd >= sliceStart {
						n, wErr := w.Write(subBytes[sliceStart:sliceEnd])
						s.pool.Put(subPooled)
						s.reportBytes(int64(n))
						if f, ok := w.(http.Flusher); ok && wErr == nil {
							f.Flush()
						}
						return int64(n), wErr
					}
					s.pool.Put(subPooled)
				}
			}
		}
	}

	totalChunks := (lastChunk - firstChunk) + 1

	window := int64(s.cfg.GetStreamPrefetchChunks())
	if window > totalChunks {
		window = totalChunks
	}
	if window < 1 {
		window = 1
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	pending := make([]*chunkJob, 0, window)
	nextSchedule := firstChunk

	schedule := func(idx int64) {
		job := &chunkJob{
			idx:  idx,
			done: make(chan struct{}),
		}
		pending = append(pending, job)
		go func(j *chunkJob) {
			defer close(j.done)
			j.res, j.err = s.loadChunk(streamCtx, wh, mh, j.idx, lastFileChunk)
		}(job)
	}

	// Always drain launched jobs on exit so every pooled buffer is returned cleanly.
	defer func() {
		cancel()
		for _, j := range pending {
			<-j.done
			if j.res.pooled != nil {
				s.pool.Put(j.res.pooled)
				j.res.pooled = nil
			}
		}
	}()

	for i := int64(0); i < window; i++ {
		schedule(nextSchedule)
		nextSchedule++
	}

	bw := bufio.NewWriterSize(w, writeBufferSize)
	flusher, canFlush := w.(http.Flusher)

	var writtenTotal int64
	for len(pending) > 0 {
		job := pending[0]
		pending = pending[1:]

		select {
		case <-job.done:
		case <-streamCtx.Done():
			if job.res.pooled != nil {
				s.pool.Put(job.res.pooled)
				job.res.pooled = nil
			}
			return writtenTotal, streamCtx.Err()
		}

		if job.err != nil {
			if job.res.pooled != nil {
				s.pool.Put(job.res.pooled)
				job.res.pooled = nil
			}
			return writtenTotal, job.err
		}

		// Schedule next lookahead chunk only while within [firstChunk, lastChunk].
		if nextSchedule <= lastChunk {
			schedule(nextSchedule)
			nextSchedule++
		}

		chunkData := job.res.data
		chunkStart := job.idx * ChunkSize

		sliceStart := int64(0)
		if job.idx == firstChunk {
			sliceStart = start - chunkStart
		}

		sliceEnd := int64(len(chunkData))
		if job.idx == lastChunk {
			wanted := (end - chunkStart) + 1
			if wanted < sliceEnd {
				sliceEnd = wanted
			}
		}

		if sliceStart < 0 || sliceStart >= int64(len(chunkData)) || sliceEnd < sliceStart {
			if job.res.pooled != nil {
				s.pool.Put(job.res.pooled)
				job.res.pooled = nil
			}
			return writtenTotal, fmt.Errorf("short chunk %d: got %d bytes, needed [%d:%d]", job.idx, len(chunkData), sliceStart, sliceEnd)
		}

		n, writeErr := bw.Write(chunkData[sliceStart:sliceEnd])
		writtenTotal += int64(n)
		s.reportBytes(int64(n))

		if job.res.pooled != nil {
			s.pool.Put(job.res.pooled)
			job.res.pooled = nil
		}
		if writeErr != nil {
			return writtenTotal, writeErr
		}

		if err := bw.Flush(); err != nil {
			return writtenTotal, err
		}
		if canFlush {
			flusher.Flush()
		}
	}

	return writtenTotal, nil
}

func curMetaKeyChannel(mh *metaHolder) int64 {
	if m := mh.get(); m != nil {
		return m.ChannelID
	}
	return 0
}

func curMetaKeyMsg(mh *metaHolder) int {
	if m := mh.get(); m != nil {
		return m.MsgID
	}
	return 0
}

func (s *Streamer) fetchSubChunkWithRetry(
	ctx context.Context,
	wh *workerHolder,
	mh *metaHolder,
	scf SubChunkFetcher,
	offset int64,
	limit int,
) ([]byte, *[]byte, error) {
	buf := s.pool.Get()
	refreshedOnce := false
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			s.pool.Put(buf)
			return nil, nil, ctx.Err()
		}
		workerID := wh.current()
		curMeta := mh.get()
		n, err := scf.FetchSubChunk(ctx, workerID, curMeta, offset, limit, (*buf)[:limit])
		if err == nil {
			return (*buf)[:n], buf, nil
		}
		if errors.Is(err, context.Canceled) {
			s.pool.Put(buf)
			return nil, nil, err
		}
		if !refreshedOnce && isFileReferenceError(err) {
			refreshedOnce = true
			if fresh, rErr := refreshMetaWithChannel(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID); rErr == nil {
				mh.set(fresh)
				continue
			}
		}
		if waitDur, isFlood := tgerr.AsFloodWait(err); isFlood {
			if nextID, nextMeta, ok := wh.failoverWithMeta(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID, waitDur); ok && nextID != "" {
				mh.set(nextMeta)
				continue
			}
			s.pool.Put(buf)
			return nil, nil, err
		}
		if attempt >= 1 {
			if nextID, nextMeta, ok := wh.failoverWithMeta(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID, 15*time.Second); ok && nextID != "" {
				mh.set(nextMeta)
			}
		}
	}
	s.pool.Put(buf)
	return nil, nil, fmt.Errorf("sub-chunk fetch failed at offset %d", offset)
}

func (s *Streamer) loadChunk(
	ctx context.Context,
	wh *workerHolder,
	mh *metaHolder,
	chunkIdx int64,
	lastFileChunk int64,
) (chunkResult, error) {
	curMeta := mh.get()
	key := ChunkKey{ChannelID: curMeta.ChannelID, MsgID: curMeta.MsgID, Index: chunkIdx}

	// Cache boundary/header/tail/small-file chunks to accelerate IDM probes and media seeking
	// without causing memcpy churn across multi-gigabyte sequential streaming.
	cacheEligible := s.cfg.GetChunkCacheMB() > 0 && (chunkIdx <= 3 || chunkIdx == lastFileChunk || curMeta.Size <= 32*ChunkSize)
	if cacheEligible {
		if cached, ok := s.cache.Get(key); ok {
			return chunkResult{data: cached}, nil
		}

		v, err, _ := s.sf.Do(key.String(), func() (any, error) {
			if cached, ok := s.cache.Get(key); ok {
				return cached, nil
			}
			pooled, n, err := s.fetchChunkWithRetry(ctx, wh, mh, chunkIdx)
			if err != nil {
				return nil, err
			}
			defer s.pool.Put(pooled)

			copied := make([]byte, n)
			copy(copied, (*pooled)[:n])
			s.cache.Add(key, copied)
			return copied, nil
		})
		if err != nil {
			return chunkResult{}, err
		}
		return chunkResult{data: v.([]byte)}, nil
	}

	pooled, n, err := s.fetchChunkWithRetry(ctx, wh, mh, chunkIdx)
	if err != nil {
		return chunkResult{}, err
	}
	return chunkResult{
		data:   (*pooled)[:n],
		pooled: pooled,
	}, nil
}

func (s *Streamer) fetchChunkWithRetry(
	ctx context.Context,
	wh *workerHolder,
	mh *metaHolder,
	chunkIdx int64,
) (*[]byte, int, error) {
	buf := s.pool.Get()
	refreshedOnce := false

	floodSleeps := 0
	for attempt := 0; attempt < maxChunkRetries; attempt++ {
		if ctx.Err() != nil {
			s.pool.Put(buf)
			return nil, 0, ctx.Err()
		}

		workerID := wh.current()
		curMeta := mh.get()

		n, err := s.fetcher.FetchChunk(ctx, workerID, curMeta, chunkIdx, *buf)
		if err == nil {
			return buf, n, nil
		}
		if errors.Is(err, context.Canceled) {
			s.pool.Put(buf)
			return nil, 0, err
		}

		// Recover expired file references seamlessly via Telegram for this worker & channel.
		if !refreshedOnce && isFileReferenceError(err) {
			refreshedOnce = true
			fresh, rErr := refreshMetaWithChannel(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID)
			if rErr == nil {
				mh.set(fresh)
				continue
			}
			s.log.Warn("Failed to refresh file_reference", zap.Int("msg_id", curMeta.MsgID), zap.String("worker", workerID), zap.Error(rErr))
		}

		// Handle FLOOD_WAIT / FLOOD_PREMIUM_WAIT cleanly:
		// 1) Coordinate worker-wide pacing across all concurrent chunk goroutines so they don't stampede.
		// 2) Rotate to another verified worker only for larger waits (>= 4s); sleep short waits inline.
		if waitDur, isFlood := tgerr.AsFloodWait(err); isFlood {
			if waitDur <= 0 {
				waitDur = 500 * time.Millisecond
			}
			if waitDur >= minFailoverFloodWait {
				if nextID, nextMeta, ok := wh.failoverWithMeta(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID, waitDur); ok {
					s.log.Warn("Worker hit FLOOD_WAIT; failed over chunk",
						zap.String("from_worker", workerID),
						zap.String("to_worker", nextID),
						zap.Duration("wait", waitDur),
					)
					mh.set(nextMeta)
					continue
				}
			}
			if waitDur <= maxInlineFloodSec && floodSleeps < maxFloodSleepsChunk {
				floodSleeps++
				attempt-- // Don't exhaust normal retry budget on short inline FLOOD_WAIT sleeps.
				jitter := time.Duration(chunkIdx%5)*60*time.Millisecond + 250*time.Millisecond
				if pacer, ok := s.fetcher.(workerFloodPacer); ok {
					pacer.NoteFloodWait(workerID, waitDur+250*time.Millisecond)
				}
				timer := time.NewTimer(waitDur + jitter)
				select {
				case <-timer.C:
					continue
				case <-ctx.Done():
					timer.Stop()
					s.pool.Put(buf)
					return nil, 0, ctx.Err()
				}
			}
			s.pool.Put(buf)
			return nil, 0, err
		}

		if attempt >= 1 {
			if nextID, nextMeta, ok := wh.failoverWithMeta(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID, 15*time.Second); ok && nextID != "" {
				mh.set(nextMeta)
				continue
			}
		}

		backoff := time.Duration(attempt+1) * 150 * time.Millisecond
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			s.pool.Put(buf)
			return nil, 0, ctx.Err()
		}
	}

	s.pool.Put(buf)
	return nil, 0, fmt.Errorf("exhausted %d retries fetching chunk %d", maxChunkRetries, chunkIdx)
}

func isFileReferenceError(err error) bool {
	if err == nil {
		return false
	}
	if tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID") {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "FILE_REFERENCE_")
}
