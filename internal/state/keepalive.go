package state

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	defaultKeepAliveInterval = 240 * time.Second
	keepAliveRequestTimeout  = 6 * time.Second
)

// KeepAliveStatus tracks the latest uptime ping outcome for a single URL.
type KeepAliveStatus struct {
	URL          string    `json:"url"`
	OK           bool      `json:"ok"`
	StatusCode   int       `json:"status_code"`
	LatencyMS    int64     `json:"latency_ms"`
	LastPing     time.Time `json:"last_ping,omitempty"`
	SuccessCount int64     `json:"success_count"`
	FailCount    int64     `json:"fail_count"`
	Error        string    `json:"error,omitempty"`
}

// KeepAliveSnapshot is returned to the Admin Panel overview API.
type KeepAliveSnapshot struct {
	Enabled     bool              `json:"enabled"`
	IntervalSec int               `json:"interval_sec"`
	Targets     []string          `json:"targets"`
	Statuses    []KeepAliveStatus `json:"statuses"`
}

// KeepAlivePinger periodically sends lightweight external HTTP GET requests to
// configured worker/external URLs so PaaS instances (e.g. Koyeb Free, Render)
// stay warm without requiring an external service like UptimeRobot.
type KeepAlivePinger struct {
	client       *http.Client
	logger       *zap.Logger
	initialDelay time.Duration

	mu       sync.RWMutex
	enabled  bool
	interval time.Duration
	order    []string
	statuses map[string]KeepAliveStatus

	notifyCh chan struct{}
	pingMu   sync.Mutex
}

// NewKeepAlivePinger creates a configurable background keep-alive pinger.
func NewKeepAlivePinger(enabled bool, intervalSec int, targets []string, logger *zap.Logger) *KeepAlivePinger {
	kp := &KeepAlivePinger{
		client:       &http.Client{Timeout: keepAliveRequestTimeout},
		logger:       logger,
		initialDelay: 5 * time.Second,
		statuses:     make(map[string]KeepAliveStatus),
		notifyCh:     make(chan struct{}, 1),
	}
	kp.applyConfig(enabled, intervalSec, targets)
	return kp
}

// Configure updates the enabled flag, ping interval, and target URLs live.
func (kp *KeepAlivePinger) Configure(enabled bool, intervalSec int, rawTargets []string) {
	kp.applyConfig(enabled, intervalSec, rawTargets)
	select {
	case kp.notifyCh <- struct{}{}:
	default:
	}
}

func (kp *KeepAlivePinger) applyConfig(enabled bool, intervalSec int, rawTargets []string) {
	if intervalSec < 30 {
		intervalSec = 240
	} else if intervalSec > 3600 {
		intervalSec = 3600
	}
	nextInterval := time.Duration(intervalSec) * time.Second

	seen := make(map[string]struct{}, len(rawTargets))
	nextOrder := make([]string, 0, len(rawTargets))
	for _, u := range rawTargets {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u == "" || (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		nextOrder = append(nextOrder, u)
	}

	kp.mu.Lock()
	kp.enabled = enabled
	kp.interval = nextInterval
	nextMap := make(map[string]KeepAliveStatus, len(nextOrder))
	for _, u := range nextOrder {
		if existing, ok := kp.statuses[u]; ok {
			nextMap[u] = existing
		} else {
			nextMap[u] = KeepAliveStatus{URL: u}
		}
	}
	kp.order = nextOrder
	kp.statuses = nextMap
	kp.mu.Unlock()
}

// Start launches the background keep-alive loop until ctx is canceled.
func (kp *KeepAlivePinger) Start(ctx context.Context) {
	if kp.logger != nil {
		if enabled, interval, targets := kp.configSnapshot(); enabled && len(targets) > 0 {
			kp.logger.Info("Keep-alive pinger enabled",
				zap.Int("interval_sec", int(interval/time.Second)),
				zap.Strings("targets", targets),
			)
		}
	}
	go func() {
		// Short startup grace so local server/workers finish binding before first ping.
		delay := kp.initialDelay
		if delay <= 0 {
			delay = 5 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if enabled, _, targets := kp.configSnapshot(); enabled && len(targets) > 0 {
				kp.PingNow(ctx)
			}
		case <-kp.notifyCh:
			timer.Stop()
		}

		for {
			enabled, interval, _ := kp.configSnapshot()
			if interval <= 0 {
				interval = defaultKeepAliveInterval
			}
			ticker := time.NewTicker(interval)
			var reset bool
			for !reset {
				select {
				case <-ctx.Done():
					ticker.Stop()
					return
				case <-kp.notifyCh:
					ticker.Stop()
					reset = true
				case <-ticker.C:
					if enabledNow, _, targetsNow := kp.configSnapshot(); enabledNow && len(targetsNow) > 0 {
						kp.PingNow(ctx)
					}
					if !enabled {
						// Loop keeps listening so turning Keep-Alive ON from /admin takes effect immediately.
						enabled = true
					}
				}
			}
		}
	}()
}

// PingNow executes an immediate keep-alive sweep across all configured targets,
// even if automatic background pinging is disabled (useful for manual Admin UI tests).
func (kp *KeepAlivePinger) PingNow(ctx context.Context) []KeepAliveStatus {
	kp.pingMu.Lock()
	defer kp.pingMu.Unlock()

	_, _, targets := kp.configSnapshot()
	if len(targets) == 0 {
		return []KeepAliveStatus{}
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(rawURL string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			kp.pingOne(ctx, rawURL)
		}(target)
	}
	wg.Wait()
	return kp.Snapshot().Statuses
}

func (kp *KeepAlivePinger) pingOne(ctx context.Context, rawURL string) {
	pingURL := rawURL
	if parsed, err := url.Parse(rawURL); err == nil && parsed.Path == "" {
		parsed.Path = "/"
		pingURL = parsed.String()
	}

	reqCtx, cancel := context.WithTimeout(ctx, keepAliveRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, pingURL, nil)
	if err != nil {
		kp.recordResult(rawURL, false, 0, 0, err.Error())
		return
	}
	req.Header.Set("User-Agent", "tg-dirl-keepalive/1.0")
	req.Header.Set("Accept", "application/json, text/plain;q=0.8, */*;q=0.5")
	req.Header.Set("Cache-Control", "no-cache")

	start := time.Now()
	resp, err := kp.client.Do(req)
	latencyMS := time.Since(start).Milliseconds()
	if err != nil {
		kp.recordResult(rawURL, false, 0, latencyMS, err.Error())
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	ok := resp.StatusCode >= 200 && resp.StatusCode < 400
	errMsg := ""
	if !ok {
		errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	kp.recordResult(rawURL, ok, resp.StatusCode, latencyMS, errMsg)
}

func (kp *KeepAlivePinger) recordResult(rawURL string, ok bool, statusCode int, latencyMS int64, errMsg string) {
	kp.mu.Lock()
	cur, tracked := kp.statuses[rawURL]
	if !tracked {
		kp.mu.Unlock()
		return
	}
	wasDown := !cur.OK && !cur.LastPing.IsZero()
	wasUp := cur.OK && !cur.LastPing.IsZero()

	cur.OK = ok
	cur.StatusCode = statusCode
	cur.LatencyMS = latencyMS
	cur.LastPing = time.Now().UTC()
	cur.Error = errMsg
	if ok {
		cur.SuccessCount++
	} else {
		cur.FailCount++
	}
	kp.statuses[rawURL] = cur
	kp.mu.Unlock()

	if kp.logger == nil {
		return
	}
	if !ok {
		kp.logger.Warn("Keep-alive ping failed",
			zap.String("url", rawURL),
			zap.Int("status_code", statusCode),
			zap.Int64("latency_ms", latencyMS),
			zap.String("error", errMsg),
		)
	} else if wasDown {
		kp.logger.Info("Keep-alive target recovered",
			zap.String("url", rawURL),
			zap.Int("status_code", statusCode),
			zap.Int64("latency_ms", latencyMS),
		)
	} else if !wasUp {
		kp.logger.Info("Keep-alive target online",
			zap.String("url", rawURL),
			zap.Int("status_code", statusCode),
			zap.Int64("latency_ms", latencyMS),
		)
	} else {
		kp.logger.Debug("Keep-alive ping ok",
			zap.String("url", rawURL),
			zap.Int("status_code", statusCode),
			zap.Int64("latency_ms", latencyMS),
		)
	}
}

func (kp *KeepAlivePinger) configSnapshot() (enabled bool, interval time.Duration, targets []string) {
	kp.mu.RLock()
	defer kp.mu.RUnlock()
	out := make([]string, len(kp.order))
	copy(out, kp.order)
	return kp.enabled, kp.interval, out
}

// Snapshot returns the current Keep-Alive settings and latest per-URL statuses.
func (kp *KeepAlivePinger) Snapshot() KeepAliveSnapshot {
	kp.mu.RLock()
	defer kp.mu.RUnlock()

	intervalSec := int(kp.interval / time.Second)
	if intervalSec <= 0 {
		intervalSec = 240
	}
	targets := make([]string, len(kp.order))
	copy(targets, kp.order)

	statuses := make([]KeepAliveStatus, 0, len(kp.order))
	for _, u := range kp.order {
		if st, ok := kp.statuses[u]; ok {
			statuses = append(statuses, st)
		}
	}
	return KeepAliveSnapshot{
		Enabled:     kp.enabled,
		IntervalSec: intervalSec,
		Targets:     targets,
		Statuses:    statuses,
	}
}
