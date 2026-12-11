package stream

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	telemetryBuckets    = 12
	telemetryBucketSec  = 5
	telemetryWindowSec  = telemetryBuckets * telemetryBucketSec
)

type metricBucket struct {
	slotID     int64
	floodWaits uint32
	chunkOK    uint32
	chunkErr   uint32
}

// TransferTelemetry describes live MTProto chunk transfer health and throughput.
type TransferTelemetry struct {
	InflightChunks int64   `json:"inflight_chunks"`
	EWMAChunkBPS   int64   `json:"ewma_chunk_bps"`
	EWMATTFBMS     int64   `json:"ewma_ttfb_ms"`
	FloodWaits1m   int     `json:"flood_waits_1m"`
	ErrorRate1m    float64 `json:"error_rate_1m"`
}

// StreamMetrics tracks rolling MTProto throughput, TTFB, inflight depth, and 1-minute fault rates.
type StreamMetrics struct {
	inflight atomic.Int64

	mu           sync.Mutex
	ewmaChunkBPS float64
	ewmaTTFBMS   float64
	buckets      [telemetryBuckets]metricBucket
	onEvent      func()
}

// NewStreamMetrics creates an empty StreamMetrics tracker.
func NewStreamMetrics() *StreamMetrics {
	return &StreamMetrics{}
}

// SetEventHook registers a non-blocking callback fired immediately on sharp fault transitions (e.g. FLOOD_WAIT).
func (m *StreamMetrics) SetEventHook(fn func()) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onEvent = fn
	m.mu.Unlock()
}

func (m *StreamMetrics) beginChunk() func(bytes int, dur time.Duration, err error, isFlood bool) {
	if m == nil {
		return func(int, time.Duration, error, bool) {}
	}
	m.inflight.Add(1)
	var done atomic.Bool
	return func(bytes int, dur time.Duration, err error, isFlood bool) {
		if done.CompareAndSwap(false, true) {
			m.inflight.Add(-1)
			m.recordChunk(bytes, dur, err, isFlood)
		}
	}
}

func (m *StreamMetrics) recordChunk(bytes int, dur time.Duration, err error, isFlood bool) {
	if m == nil {
		return
	}
	nowSlot := time.Now().Unix() / telemetryBucketSec
	var hook func()

	m.mu.Lock()
	idx := int(nowSlot % telemetryBuckets)
	if idx < 0 {
		idx += telemetryBuckets
	}
	if m.buckets[idx].slotID != nowSlot {
		m.buckets[idx] = metricBucket{slotID: nowSlot}
	}
	if err != nil {
		m.buckets[idx].chunkErr++
		if isFlood {
			m.buckets[idx].floodWaits++
			hook = m.onEvent
		}
	} else {
		m.buckets[idx].chunkOK++
		if dur > 0 {
			ms := float64(dur.Microseconds()) / 1000.0
			if ms < 1.0 {
				ms = 1.0
			}
			if m.ewmaTTFBMS <= 0 {
				m.ewmaTTFBMS = ms
			} else {
				m.ewmaTTFBMS = m.ewmaTTFBMS*0.75 + ms*0.25
			}
			// Only update throughput EWMA on full chunks or substantial transfers so 256 KiB metadata probes don't skew BPS down.
			if bytes >= 262144 {
				secs := dur.Seconds()
				if secs < 0.005 {
					secs = 0.005
				}
				bps := float64(bytes) / secs
				if bps > 250_000_000 {
					bps = 250_000_000
				}
				if m.ewmaChunkBPS <= 0 {
					m.ewmaChunkBPS = bps
				} else {
					m.ewmaChunkBPS = m.ewmaChunkBPS*0.75 + bps*0.25
				}
			}
		}
	}
	m.mu.Unlock()

	if hook != nil {
		hook()
	}
}

// RecordFlood signals an MTProto FLOOD_WAIT event independently of FetchSubChunk timing.
func (m *StreamMetrics) RecordFlood() {
	if m == nil {
		return
	}
	nowSlot := time.Now().Unix() / telemetryBucketSec
	m.mu.Lock()
	idx := int(nowSlot % telemetryBuckets)
	if idx < 0 {
		idx += telemetryBuckets
	}
	if m.buckets[idx].slotID != nowSlot {
		m.buckets[idx] = metricBucket{slotID: nowSlot}
	}
	m.buckets[idx].floodWaits++
	hook := m.onEvent
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
}

// Snapshot returns an atomic rolling summary of transfer health and throughput.
func (m *StreamMetrics) Snapshot() TransferTelemetry {
	if m == nil {
		return TransferTelemetry{}
	}
	cutoffSlot := (time.Now().Unix() - telemetryWindowSec) / telemetryBucketSec

	m.mu.Lock()
	var floods, okCnt, errCnt int
	for _, b := range m.buckets {
		if b.slotID <= cutoffSlot {
			continue
		}
		floods += int(b.floodWaits)
		okCnt += int(b.chunkOK)
		errCnt += int(b.chunkErr)
	}
	bps := int64(m.ewmaChunkBPS)
	ttfb := int64(m.ewmaTTFBMS)
	m.mu.Unlock()

	var errRate float64
	if total := okCnt + errCnt; total > 0 {
		errRate = float64(errCnt) / float64(total)
	}
	return TransferTelemetry{
		InflightChunks: m.inflight.Load(),
		EWMAChunkBPS:   bps,
		EWMATTFBMS:     ttfb,
		FloodWaits1m:   floods,
		ErrorRate1m:    errRate,
	}
}
