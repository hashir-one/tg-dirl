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
	minStripeChunks      = 8 // Stripe across K bots only on multi-chunk (>= 8 MiB) playback/download streams
)

type workerFloodPacer interface {
	NoteFloodWait(workerID string, d time.Duration)
}

const subChunkBlockSize int64 = 262144 // 256 KiB aligned MTProto sub-block for instant small header/cue probes

// SubChunkFetcher is an optional extension allowing aligned sub-block reads (e.g. 256 KiB) for tiny probes.
type SubChunkFetcher interface {
	FetchSubChunk(ctx context.Context, workerID string, meta *tginternal.FileMeta, offset int64, limit int, dst []byte) (int, error)
}

// AcquiredWorker binds a pool worker ID with its stream-slot release callback.
type AcquiredWorker struct {
	WorkerID string
	Release  func()
}

// MultiWorkerChunkFetcher optionally allows acquiring up to count distinct healthy bots for parallel chunk striping.
type MultiWorkerChunkFetcher interface {
	AcquireStreamWorkers(ctx context.Context, fileSize int64, exclude map[string]bool, count int) ([]AcquiredWorker, error)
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
	metrics  *StreamMetrics

	mu      sync.RWMutex
	workers map[string]*tginternal.Worker
}

// NewTelegramFetcher creates a TelegramFetcher backed by pool and resolver.
func NewTelegramFetcher(pool *tginternal.Pool, resolver *tginternal.MediaResolver) *TelegramFetcher {
	return &TelegramFetcher{
		pool:     pool,
		resolver: resolver,
		metrics:  NewStreamMetrics(),
		workers:  make(map[string]*tginternal.Worker),
	}
}

// Telemetry returns live MTProto chunk throughput, TTFB, inflight, and fault telemetry.
func (f *TelegramFetcher) Telemetry() TransferTelemetry {
	if f == nil || f.metrics == nil {
		return TransferTelemetry{}
	}
	return f.metrics.Snapshot()
}

// SetEventHook registers a non-blocking callback invoked when sharp MTProto faults (e.g. FLOOD_WAIT) happen.
func (f *TelegramFetcher) SetEventHook(fn func()) {
	if f != nil && f.metrics != nil {
		f.metrics.SetEventHook(fn)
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

func (f *TelegramFetcher) AcquireStreamWorkers(_ context.Context, _ int64, exclude map[string]bool, count int) ([]AcquiredWorker, error) {
	picked, err := f.pool.AcquireDistinctWorkers(exclude, count)
	if err != nil {
		return nil, err
	}
	out := make([]AcquiredWorker, len(picked))
	f.mu.Lock()
	for i, w := range picked {
		f.workers[w.ID] = w
		out[i] = AcquiredWorker{WorkerID: w.ID, Release: w.AcquireStream()}
	}
	f.mu.Unlock()
	return out, nil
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
	if f != nil && f.metrics != nil {
		f.metrics.RecordFlood()
	}
}

func (f *TelegramFetcher) NoteFloodWait(workerID string, d time.Duration) {
	if w, ok := f.getWorker(workerID); ok {
		w.NoteFloodWait(d)
	}
	if f != nil && f.metrics != nil {
		f.metrics.RecordFlood()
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

	finishMetric := f.metrics.beginChunk()
	startAt := time.Now()

	resp, err := tg.NewClient(inv).UploadGetFile(reqCtx, &tg.UploadGetFileRequest{
		CDNSupported: false,
		Location:     meta.Location,
		Offset:       offset,
		Limit:        limit,
	})
	if err != nil {
		_, isFlood := tgerr.AsFloodWait(err)
		finishMetric(0, time.Since(startAt), err, isFlood)
		return 0, err
	}

	switch res := resp.(type) {
	case *tg.UploadFile:
		n := copy(dst, res.Bytes)
		finishMetric(n, time.Since(startAt), nil, false)
		return n, nil
	case *tg.UploadFileCDNRedirect:
		cdnErr := fmt.Errorf("unexpected CDN redirect to DC %d despite CDNSupported=false", res.DCID)
		finishMetric(0, time.Since(startAt), cdnErr, false)
		return 0, cdnErr
	default:
		uErr := fmt.Errorf("unexpected upload.getFile response %T", resp)
		finishMetric(0, time.Since(startAt), uErr, false)
		return 0, uErr
	}
}

// Streamer coordinates range-bounded parallel MTProto chunk prefetching with bounded RAM usage
// and optional K-bot chunk striping on longer playback/download ranges.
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

// TransferTelemetry returns rolling MTProto transfer stats from fetcher when supported.
func (s *Streamer) TransferTelemetry() TransferTelemetry {
	if s == nil || s.fetcher == nil {
		return TransferTelemetry{}
	}
	if tp, ok := s.fetcher.(interface{ Telemetry() TransferTelemetry }); ok {
		return tp.Telemetry()
	}
	return TransferTelemetry{}
}

// SetEventHook forwards urgent fault notification callbacks to fetcher telemetry.
func (s *Streamer) SetEventHook(fn func()) {
	if s == nil || s.fetcher == nil {
		return
	}
	if eh, ok := s.fetcher.(interface{ SetEventHook(func()) }); ok {
		eh.SetEventHook(fn)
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

type stripeSlot struct {
	mu       sync.Mutex
	workerID string
	release  func()
	meta     *tginternal.FileMeta
	metaErr  bool
}

type stripePool struct {
	mu       sync.Mutex
	slots    []*stripeSlot
	tried    map[string]bool
	fileSize int64
}

func newStripePool(workers []AcquiredWorker, primaryMeta *tginternal.FileMeta, fileSize int64) *stripePool {
	slots := make([]*stripeSlot, len(workers))
	for i, aw := range workers {
		var m *tginternal.FileMeta
		if i == 0 {
			m = primaryMeta
		}
		slots[i] = &stripeSlot{
			workerID: aw.WorkerID,
			release:  aw.Release,
			meta:     m,
		}
	}
	return &stripePool{
		slots:    slots,
		tried:    make(map[string]bool),
		fileSize: fileSize,
	}
}

func (sp *stripePool) primarySlot() *stripeSlot {
	sp.mu.Lock()
	s := sp.slots[0]
	sp.mu.Unlock()
	return s
}

func (sp *stripePool) slotForChunk(chunkIdx int64) *stripeSlot {
	sp.mu.Lock()
	idx := int(chunkIdx % int64(len(sp.slots)))
	if idx < 0 {
		idx = -idx
	}
	s := sp.slots[idx]
	sp.mu.Unlock()
	return s
}

func (sp *stripePool) close() {
	sp.mu.Lock()
	slots := append([]*stripeSlot(nil), sp.slots...)
	sp.mu.Unlock()
	for _, slot := range slots {
		slot.mu.Lock()
		if slot.release != nil {
			slot.release()
			slot.release = nil
		}
		slot.mu.Unlock()
	}
}

func (sp *stripePool) ensureSlotMeta(
	ctx context.Context,
	fetcher ChunkFetcher,
	slot *stripeSlot,
	channelID int64,
	msgID int,
) (string, *tginternal.FileMeta, error) {
	slot.mu.Lock()
	if slot.meta != nil {
		wid, m := slot.workerID, slot.meta
		slot.mu.Unlock()
		return wid, m, nil
	}
	if !slot.metaErr && slot.workerID != "" {
		wid := slot.workerID
		slot.mu.Unlock()
		m, err := metaForWorkerWithChannel(ctx, fetcher, channelID, msgID, wid)
		if err == nil {
			slot.mu.Lock()
			if slot.workerID == wid && slot.meta == nil {
				slot.meta = m
			}
			curW, curM := slot.workerID, slot.meta
			slot.mu.Unlock()
			if curM != nil {
				return curW, curM, nil
			}
			return wid, m, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return "", nil, err
		}
		// Failed resolving lazy stripe bot: mark cooldown and failover to another bot (or primary).
		if nextW, nextM, ok := sp.failoverSlot(ctx, fetcher, slot, channelID, msgID, wid, 30*time.Second); ok {
			return nextW, nextM, nil
		}
		slot.mu.Lock()
		slot.metaErr = true
		slot.mu.Unlock()
	} else {
		slot.mu.Unlock()
	}

	// Fallback cleanly to primary slot if extra stripe slot could not resolve.
	prim := sp.primarySlot()
	if prim != slot {
		return sp.ensureSlotMeta(ctx, fetcher, prim, channelID, msgID)
	}
	return "", nil, tginternal.ErrNoHealthyWorker
}

func (sp *stripePool) failoverSlot(
	ctx context.Context,
	fetcher ChunkFetcher,
	slot *stripeSlot,
	channelID int64,
	msgID int,
	failedID string,
	cooldown time.Duration,
) (string, *tginternal.FileMeta, bool) {
	slot.mu.Lock()
	if failedID != "" && slot.workerID != "" && slot.workerID != failedID && slot.meta != nil {
		wid, m := slot.workerID, slot.meta
		slot.mu.Unlock()
		return wid, m, true
	}
	slot.mu.Unlock()

	sp.mu.Lock()
	excluded := make(map[string]bool, len(sp.tried)+len(sp.slots)+2)
	for k, v := range sp.tried {
		excluded[k] = v
	}
	for _, s := range sp.slots {
		if s != slot {
			s.mu.Lock()
			if s.workerID != "" {
				excluded[s.workerID] = true
			}
			s.mu.Unlock()
		}
	}
	if failedID != "" {
		excluded[failedID] = true
	}
	fileSize := sp.fileSize
	sp.mu.Unlock()

	var nextID string
	var nextRelease func()
	var nextMeta *tginternal.FileMeta
	for attempt := 0; attempt < 4; attempt++ {
		candID, candRelease, err := fetcher.AcquireStreamWorker(ctx, fileSize, excluded)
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
		excluded[candID] = true
		sp.mu.Lock()
		sp.tried[candID] = true
		sp.mu.Unlock()
	}
	if nextID == "" {
		return "", nil, false
	}

	if failedID != "" {
		fetcher.MarkWorkerCooldown(failedID, cooldown)
		sp.mu.Lock()
		sp.tried[failedID] = true
		sp.mu.Unlock()
	}

	slot.mu.Lock()
	if slot.release != nil {
		slot.release()
	}
	slot.workerID = nextID
	slot.release = nextRelease
	slot.meta = nextMeta
	slot.metaErr = false
	slot.mu.Unlock()
	return nextID, nextMeta, true
}

func (sp *stripePool) setSlotMeta(slot *stripeSlot, expectedWorkerID string, fresh *tginternal.FileMeta) {
	if slot == nil || fresh == nil {
		return
	}
	slot.mu.Lock()
	if slot.workerID == expectedWorkerID {
		slot.meta = fresh
	}
	slot.mu.Unlock()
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

func acquireStripeWorkers(ctx context.Context, fetcher ChunkFetcher, fileSize int64, wantK int) ([]AcquiredWorker, error) {
	if wantK < 1 {
		wantK = 1
	}
	if mw, ok := fetcher.(MultiWorkerChunkFetcher); ok && wantK > 1 {
		return mw.AcquireStreamWorkers(ctx, fileSize, nil, wantK)
	}
	firstID, firstRelease, err := fetcher.AcquireStreamWorker(ctx, fileSize, nil)
	if err != nil {
		return nil, err
	}
	list := make([]AcquiredWorker, 0, wantK)
	list = append(list, AcquiredWorker{WorkerID: firstID, Release: firstRelease})
	if wantK > 1 {
		excluded := map[string]bool{firstID: true}
		for len(list) < wantK {
			id, rel, wErr := fetcher.AcquireStreamWorker(ctx, fileSize, excluded)
			if wErr != nil || id == "" || excluded[id] {
				if rel != nil {
					rel()
				}
				break
			}
			excluded[id] = true
			list = append(list, AcquiredWorker{WorkerID: id, Release: rel})
		}
	}
	return list, nil
}

// WarmBoundaryChunks populates ChunkCache asynchronously with the opening chunk (0) and tail
// container chunk (moov / MKV Cues) so browser <video> and VLC start cleanly from RAM.
func (s *Streamer) WarmBoundaryChunks(ctx context.Context, meta *tginternal.FileMeta) {
	if s == nil || meta == nil || meta.Size <= 0 || s.cfg.GetChunkCacheMB() <= 0 || s.fetcher == nil {
		return
	}
	lastChunk := (meta.Size - 1) / ChunkSize
	targets := []int64{0}
	if lastChunk > 0 {
		targets = append(targets, lastChunk)
	}

	allCached := true
	for _, idx := range targets {
		key := ChunkKey{ChannelID: meta.ChannelID, MsgID: meta.MsgID, Index: idx}
		if _, ok := s.cache.Get(key); !ok {
			allCached = false
			break
		}
	}
	if allCached {
		return
	}

	workers, err := acquireStripeWorkers(ctx, s.fetcher, meta.Size, 1)
	if err != nil || len(workers) == 0 {
		return
	}
	primaryMeta, err := metaForWorkerWithChannel(ctx, s.fetcher, meta.ChannelID, meta.MsgID, workers[0].WorkerID)
	if err != nil {
		workers[0].Release()
		return
	}
	sp := newStripePool(workers, primaryMeta, meta.Size)
	defer sp.close()

	for _, idx := range targets {
		if ctx.Err() != nil {
			return
		}
		res, lErr := s.loadChunk(ctx, sp, meta.ChannelID, meta.MsgID, idx, lastChunk)
		if lErr == nil && res.pooled != nil {
			s.pool.Put(res.pooled)
		}
	}
}

// StreamRange streams inclusive byte range [start, end] of meta directly to w.
// It prefetches up to STREAM_PREFETCH_CHUNKS 1 MiB chunks concurrently, striping across K bots on longer ranges.
func (s *Streamer) StreamRange(ctx context.Context, w io.Writer, meta *tginternal.FileMeta, start, end int64) (int64, error) {
	if meta == nil || meta.Size <= 0 || end < start {
		return 0, nil
	}

	firstChunk := start / ChunkSize
	lastChunk := end / ChunkSize
	lastFileChunk := (meta.Size - 1) / ChunkSize
	totalChunks := (lastChunk - firstChunk) + 1

	wantK := 1
	if totalChunks >= minStripeChunks {
		wantK = s.cfg.GetEffectiveStreamStripeBots()
		if wantK < 1 {
			wantK = 1
		}
	}

	workers, err := acquireStripeWorkers(ctx, s.fetcher, meta.Size, wantK)
	if err != nil {
		return 0, err
	}

	// Ensure primary worker[0] resolves metadata with initial failover just like single-worker mode.
	primarySlot := &stripeSlot{
		workerID: workers[0].WorkerID,
		release:  workers[0].Release,
	}
	sp := &stripePool{
		slots:    make([]*stripeSlot, len(workers)),
		tried:    make(map[string]bool),
		fileSize: meta.Size,
	}
	sp.slots[0] = primarySlot
	for i := 1; i < len(workers); i++ {
		sp.slots[i] = &stripeSlot{
			workerID: workers[i].WorkerID,
			release:  workers[i].Release,
		}
	}
	defer sp.close()

	primaryMeta, err := metaForWorkerWithChannel(ctx, s.fetcher, meta.ChannelID, meta.MsgID, primarySlot.workerID)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return 0, fmt.Errorf("resolve worker file reference: %w", err)
		}
		nextID, nextMeta, ok := sp.failoverSlot(ctx, s.fetcher, primarySlot, meta.ChannelID, meta.MsgID, primarySlot.workerID, 30*time.Second)
		if !ok {
			return 0, fmt.Errorf("resolve worker file reference: %w", err)
		}
		s.log.Warn("Worker failed resolving message metadata; failing over",
			zap.Int("msg_id", meta.MsgID),
			zap.String("from_worker", primarySlot.workerID),
			zap.String("to_worker", nextID),
			zap.Error(err),
		)
		primaryMeta = nextMeta
	} else {
		primarySlot.mu.Lock()
		primarySlot.meta = primaryMeta
		primarySlot.mu.Unlock()
	}

	// Fast path for tiny bounded probes (<= 256 KiB aligned inside a single sub-block) when uncached:
	// retrieves a 256 KiB MTProto block instead of stalling on a full 1 MiB Telegram read.
	if scf, hasSub := s.fetcher.(SubChunkFetcher); hasSub && firstChunk == lastChunk {
		subIdxStart := start / subChunkBlockSize
		subIdxEnd := end / subChunkBlockSize
		if subIdxStart == subIdxEnd {
			subOffset := subIdxStart * subChunkBlockSize
			key := ChunkKey{ChannelID: primaryMeta.ChannelID, MsgID: primaryMeta.MsgID, Index: firstChunk}
			if _, cachedHit := s.cache.Get(key); !cachedHit {
				if subBytes, subPooled, subErr := s.fetchSubChunkWithRetry(ctx, sp, primarySlot, scf, meta.ChannelID, meta.MsgID, subOffset, int(subChunkBlockSize)); subErr == nil {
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

	window := int64(s.cfg.GetStreamPrefetchChunks())
	if wantK > 1 && int64(wantK) > window {
		window = int64(wantK)
	}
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
			j.res, j.err = s.loadChunk(streamCtx, sp, meta.ChannelID, meta.MsgID, j.idx, lastFileChunk)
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

func (s *Streamer) fetchSubChunkWithRetry(
	ctx context.Context,
	sp *stripePool,
	slot *stripeSlot,
	scf SubChunkFetcher,
	channelID int64,
	msgID int,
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
		workerID, curMeta, mErr := sp.ensureSlotMeta(ctx, s.fetcher, slot, channelID, msgID)
		if mErr != nil {
			s.pool.Put(buf)
			return nil, nil, mErr
		}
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
				sp.setSlotMeta(slot, workerID, fresh)
				continue
			}
		}
		if waitDur, isFlood := tgerr.AsFloodWait(err); isFlood {
			if nextID, _, ok := sp.failoverSlot(ctx, s.fetcher, slot, curMeta.ChannelID, curMeta.MsgID, workerID, waitDur); ok && nextID != "" {
				continue
			}
			s.pool.Put(buf)
			return nil, nil, err
		}
		if attempt >= 1 {
			_, _, _ = sp.failoverSlot(ctx, s.fetcher, slot, curMeta.ChannelID, curMeta.MsgID, workerID, 15*time.Second)
		}
	}
	s.pool.Put(buf)
	return nil, nil, fmt.Errorf("sub-chunk fetch failed at offset %d", offset)
}

func (s *Streamer) loadChunk(
	ctx context.Context,
	sp *stripePool,
	channelID int64,
	msgID int,
	chunkIdx int64,
	lastFileChunk int64,
) (chunkResult, error) {
	prim := sp.primarySlot()
	_, primMeta, mErr := sp.ensureSlotMeta(ctx, s.fetcher, prim, channelID, msgID)
	if mErr != nil {
		return chunkResult{}, mErr
	}
	key := ChunkKey{ChannelID: primMeta.ChannelID, MsgID: primMeta.MsgID, Index: chunkIdx}
	slot := sp.slotForChunk(chunkIdx)

	// Cache boundary/header/tail/small-file chunks to accelerate probes and media seeking
	// without causing memcpy churn across multi-gigabyte sequential streaming.
	cacheEligible := s.cfg.GetChunkCacheMB() > 0 && (chunkIdx <= 3 || chunkIdx == lastFileChunk || primMeta.Size <= 32*ChunkSize)
	if cacheEligible {
		if cached, ok := s.cache.Get(key); ok {
			return chunkResult{data: cached}, nil
		}

		v, err, _ := s.sf.Do(key.String(), func() (any, error) {
			if cached, ok := s.cache.Get(key); ok {
				return cached, nil
			}
			pooled, n, err := s.fetchChunkWithRetry(ctx, sp, slot, channelID, msgID, chunkIdx)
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

	pooled, n, err := s.fetchChunkWithRetry(ctx, sp, slot, channelID, msgID, chunkIdx)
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
	sp *stripePool,
	slot *stripeSlot,
	channelID int64,
	msgID int,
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

		workerID, curMeta, mErr := sp.ensureSlotMeta(ctx, s.fetcher, slot, channelID, msgID)
		if mErr != nil {
			s.pool.Put(buf)
			return nil, 0, mErr
		}

		n, err := s.fetcher.FetchChunk(ctx, workerID, curMeta, chunkIdx, *buf)
		if err == nil {
			return buf, n, nil
		}
		if errors.Is(err, context.Canceled) {
			s.pool.Put(buf)
			return nil, 0, err
		}

		if !refreshedOnce && isFileReferenceError(err) {
			refreshedOnce = true
			if fresh, rErr := refreshMetaWithChannel(ctx, s.fetcher, curMeta.ChannelID, curMeta.MsgID, workerID); rErr == nil {
				sp.setSlotMeta(slot, workerID, fresh)
				continue
			} else {
				s.log.Warn("Failed to refresh file_reference", zap.Int("msg_id", curMeta.MsgID), zap.String("worker", workerID), zap.Error(rErr))
			}
		}

		if waitDur, isFlood := tgerr.AsFloodWait(err); isFlood {
			if waitDur <= 0 {
				waitDur = 500 * time.Millisecond
			}
			if waitDur >= minFailoverFloodWait {
				if nextID, _, ok := sp.failoverSlot(ctx, s.fetcher, slot, curMeta.ChannelID, curMeta.MsgID, workerID, waitDur); ok {
					s.log.Warn("Worker hit FLOOD_WAIT; failed over chunk",
						zap.String("from_worker", workerID),
						zap.String("to_worker", nextID),
						zap.Duration("wait", waitDur),
					)
					continue
				}
			}
			if waitDur <= maxInlineFloodSec && floodSleeps < maxFloodSleepsChunk {
				floodSleeps++
				attempt--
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
			if _, _, ok := sp.failoverSlot(ctx, s.fetcher, slot, curMeta.ChannelID, curMeta.MsgID, workerID, 15*time.Second); ok {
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
