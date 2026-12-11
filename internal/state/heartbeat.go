package state

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	tgcrypto "tg-dirl/internal/crypto"
)

const (
	defaultHeartbeatInterval = 4 * time.Second
	minEventHeartbeatGap     = 500 * time.Millisecond
)

// HeartbeatPayload carries rich real-time telemetry from a worker node to Main.
type HeartbeatPayload struct {
	URL                  string  `json:"url"`
	NodeID               string  `json:"node_id,omitempty"`
	Ready                bool    `json:"ready"`
	Mode                 string  `json:"mode"`
	NodeRole             string  `json:"node_role,omitempty"`
	Version              string  `json:"version,omitempty"`
	Commit               string  `json:"commit,omitempty"`
	VersionLabel         string  `json:"version_label,omitempty"`
	BuildTime            string  `json:"build_time,omitempty"`
	BotWorkers           int     `json:"bot_workers"`
	BotTotal             int     `json:"bot_total"`
	BotReady             int     `json:"bot_ready"`
	BotCooldown          int     `json:"bot_cooldown"`
	ActiveStreams        int64   `json:"active_streams"`
	ActiveInline         int64   `json:"active_inline"`
	ActiveDownloads      int64   `json:"active_downloads"`
	MaxConcurrentStreams int     `json:"max_concurrent_streams"`
	InflightChunks       int64   `json:"inflight_chunks"`
	MaxInflight          int64   `json:"max_inflight"`
	EWMAChunkBPS         int64   `json:"ewma_chunk_bps"`
	EWMATTFBMS           int64   `json:"ewma_ttfb_ms"`
	FloodWaits1m         int     `json:"flood_waits_1m"`
	ErrorRate1m          float64 `json:"error_rate_1m"`
	RSSMB                int64   `json:"rss_mb"`
	MemLimitMB           int64   `json:"mem_limit_mb"`
	SentAtUnixMS         int64   `json:"sent_at_unix_ms,omitempty"`
}

// HeartbeatPusher pushes HMAC-authenticated worker telemetry to Main every ~4s
// and immediately on fault/load shifts.
type HeartbeatPusher struct {
	targetURL string
	signer    *tgcrypto.Signer
	buildFn   func() HeartbeatPayload
	client    *http.Client
	log       *zap.Logger

	interval time.Duration
	eventCh  chan struct{}

	mu       sync.Mutex
	lastPush time.Time
}

// NewHeartbeatPusher initializes a background heartbeat sender when mainBaseURL and signer are valid.
func NewHeartbeatPusher(
	mainBaseURL string,
	selfBaseURL string,
	signer *tgcrypto.Signer,
	buildFn func() HeartbeatPayload,
	log *zap.Logger,
) *HeartbeatPusher {
	mainClean := strings.TrimRight(strings.TrimSpace(mainBaseURL), "/")
	selfClean := strings.TrimRight(strings.TrimSpace(selfBaseURL), "/")
	if mainClean == "" || signer == nil || buildFn == nil || strings.EqualFold(mainClean, selfClean) {
		return nil
	}
	if !strings.HasPrefix(mainClean, "https://") && !strings.HasPrefix(mainClean, "http://") {
		return nil
	}
	if log == nil {
		log = zap.NewNop()
	}
	tr := &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	return &HeartbeatPusher{
		targetURL: mainClean + "/internal/cluster/heartbeat",
		signer:    signer,
		buildFn:   buildFn,
		client:    &http.Client{Timeout: 2 * time.Second, Transport: tr},
		log:       log.Named("heartbeat"),
		interval:  defaultHeartbeatInterval,
		eventCh:   make(chan struct{}, 1),
	}
}

// NotifyEvent requests an immediate telemetry push, rate-limited to avoid flood storms.
func (hp *HeartbeatPusher) NotifyEvent() {
	if hp == nil {
		return
	}
	select {
	case hp.eventCh <- struct{}{}:
	default:
	}
}

// Start pushes heartbeats periodically until ctx is canceled.
func (hp *HeartbeatPusher) Start(ctx context.Context) {
	if hp == nil {
		return
	}
	go func() {
		hp.PushOnce(ctx)
		ticker := time.NewTicker(hp.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				hp.PushOnce(ctx)
			case <-hp.eventCh:
				hp.mu.Lock()
				tooSoon := time.Since(hp.lastPush) < minEventHeartbeatGap
				hp.mu.Unlock()
				if !tooSoon {
					hp.PushOnce(ctx)
				}
			}
		}
	}()
}

// PushOnce constructs, signs, and sends one heartbeat payload synchronously.
func (hp *HeartbeatPusher) PushOnce(ctx context.Context) {
	if hp == nil {
		return
	}
	payload := hp.buildFn()
	payload.SentAtUnixMS = time.Now().UTC().UnixMilli()
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ts := time.Now().Unix()
	sig := hp.signer.SignClusterPayload(ts, body)

	pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pCtx, http.MethodPost, hp.targetURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Aurora-TS", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Aurora-Sig", sig)

	resp, err := hp.client.Do(req)
	if err != nil {
		hp.log.Debug("Cluster heartbeat push failed", zap.String("target", hp.targetURL), zap.Error(err))
		return
	}
	_ = resp.Body.Close()

	hp.mu.Lock()
	hp.lastPush = time.Now()
	hp.mu.Unlock()
}
