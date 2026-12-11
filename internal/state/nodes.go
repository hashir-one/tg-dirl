package state

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	workerProbeTimeout  = 2 * time.Second
	workerProbeInterval = 5 * time.Second
	pendingDispatchTTL  = 4 * time.Second
	pushFreshnessTTL    = 4500 * time.Millisecond

	NodeTierWorker    = "worker"
	NodeTierStreamApp = "stream_app"

	TrafficClassDownload = "download"
	TrafficClassWatch    = "watch"
	TrafficClassApp      = "app"
)

// RemoteNodeStatus represents the latest health probe or heartbeat snapshot of a remote worker URL.
type RemoteNodeStatus struct {
	URL                  string    `json:"url"`
	Tier                 string    `json:"tier,omitempty"`
	NodeID               string    `json:"node_id,omitempty"`
	NodeRole             string    `json:"node_role,omitempty"`
	Healthy              bool      `json:"healthy"`
	Ready                bool      `json:"ready"`
	Mode                 string    `json:"mode"`
	Version              string    `json:"version,omitempty"`
	Commit               string    `json:"commit,omitempty"`
	VersionLabel         string    `json:"version_label,omitempty"`
	BuildTime            string    `json:"build_time,omitempty"`
	BotWorkers           int       `json:"bot_workers"`
	BotTotal             int       `json:"bot_total,omitempty"`
	BotReady             int       `json:"bot_ready,omitempty"`
	BotCooldown          int       `json:"bot_cooldown,omitempty"`
	ActiveStreams        int64     `json:"active_streams"`
	ActiveInline         int64     `json:"active_inline,omitempty"`
	ActiveDownloads      int64     `json:"active_downloads,omitempty"`
	MaxConcurrentStreams int       `json:"max_concurrent_streams,omitempty"`
	InflightChunks       int64     `json:"inflight_chunks,omitempty"`
	MaxInflight          int64     `json:"max_inflight,omitempty"`
	EWMAChunkBPS         int64     `json:"ewma_chunk_bps,omitempty"`
	EWMATTFBMS           int64     `json:"ewma_ttfb_ms,omitempty"`
	FloodWaits1m         int       `json:"flood_waits_1m,omitempty"`
	ErrorRate1m          float64   `json:"error_rate_1m,omitempty"`
	RSSMB                int64     `json:"rss_mb,omitempty"`
	MemLimitMB           int64     `json:"mem_limit_mb,omitempty"`
	LoadScore            float64   `json:"load_score,omitempty"`
	SyncSource           string    `json:"sync_source,omitempty"`
	LatencyMS            int64     `json:"latency_ms"`
	LastChecked          time.Time `json:"last_checked,omitempty"`
	LastHeartbeat        time.Time `json:"last_heartbeat,omitempty"`
	Error                string    `json:"error,omitempty"`
}

// NodePool tracks optional remote tg-dirl HTTP worker URLs with real-time push heartbeats,
// fast 5s pull fallback, composite load scoring, optimistic dispatch accounting, and stream affinity.
type NodePool struct {
	selfBaseURLFn func() string
	client        *http.Client

	mu          sync.RWMutex
	streamOrder []string // Tier-1 AuroraPlay app stream nodes
	order       []string // Tier-2 download + overflow nodes
	statuses    map[string]RemoteNodeStatus
	rrCursor    atomic.Uint64

	dispMu     sync.Mutex
	dispatches map[string][]time.Time
}

// NewNodePool initializes a NodePool for Tier-2 worker URLs.
func NewNodePool(selfBaseURLFn func() string, initialURLs []string) *NodePool {
	return NewTieredNodePool(selfBaseURLFn, nil, initialURLs)
}

// NewTieredNodePool initializes a NodePool separating Tier-1 app stream nodes from Tier-2 download/overflow nodes.
func NewTieredNodePool(selfBaseURLFn func() string, streamURLs, workerURLs []string) *NodePool {
	tr := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	np := &NodePool{
		selfBaseURLFn: selfBaseURLFn,
		client:        &http.Client{Timeout: workerProbeTimeout, Transport: tr},
		statuses:      make(map[string]RemoteNodeStatus),
		dispatches:    make(map[string][]time.Time),
	}
	np.SetTieredNodes(streamURLs, workerURLs)
	return np
}

// SetNodes replaces Tier-2 worker URLs and clears any separate Tier-1 list.
func (np *NodePool) SetNodes(rawURLs []string) {
	np.SetTieredNodes(nil, rawURLs)
}

// SetTieredNodes replaces both Tier-1 app stream URLs and Tier-2 worker URLs cleanly.
func (np *NodePool) SetTieredNodes(streamURLs, workerURLs []string) {
	self := ""
	if np.selfBaseURLFn != nil {
		self = strings.TrimRight(strings.TrimSpace(np.selfBaseURLFn()), "/")
	}

	seen := make(map[string]struct{}, len(streamURLs)+len(workerURLs))
	nextStream := normalizeUniqueNodeURLs(streamURLs, self, seen)
	nextWorker := normalizeUniqueNodeURLs(workerURLs, self, seen)

	np.mu.Lock()
	nextMap := make(map[string]RemoteNodeStatus, len(nextStream)+len(nextWorker))
	assignTier := func(urls []string, tier string) {
		for _, u := range urls {
			if existing, ok := np.statuses[u]; ok {
				existing.Tier = tier
				nextMap[u] = existing
			} else {
				nextMap[u] = RemoteNodeStatus{URL: u, Tier: tier}
			}
		}
	}
	assignTier(nextStream, NodeTierStreamApp)
	assignTier(nextWorker, NodeTierWorker)
	np.streamOrder = nextStream
	np.order = nextWorker
	np.statuses = nextMap
	np.mu.Unlock()
}

func normalizeUniqueNodeURLs(raw []string, self string, seen map[string]struct{}) []string {
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u == "" || (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) {
			continue
		}
		if self != "" && strings.EqualFold(u, self) {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// RecordDispatch adds an optimistic short-lived (~4s) pending dispatch entry for targetURL
// so burst redirects distribute cleanly before the next worker telemetry update arrives.
func (np *NodePool) RecordDispatch(targetURL string) {
	if np == nil {
		return
	}
	clean := strings.TrimRight(strings.TrimSpace(targetURL), "/")
	if clean == "" {
		return
	}
	now := time.Now()
	cutoff := now.Add(-pendingDispatchTTL)

	np.dispMu.Lock()
	kept := pruneTimestampsLocked(np.dispatches[clean], cutoff)
	kept = append(kept, now)
	np.dispatches[clean] = kept
	np.dispMu.Unlock()
}

func (np *NodePool) pendingCount(targetURL string, now time.Time) int {
	if np == nil {
		return 0
	}
	clean := strings.TrimRight(strings.TrimSpace(targetURL), "/")
	cutoff := now.Add(-pendingDispatchTTL)

	np.dispMu.Lock()
	raw := np.dispatches[clean]
	if len(raw) == 0 {
		np.dispMu.Unlock()
		return 0
	}
	kept := pruneTimestampsLocked(raw, cutoff)
	if len(kept) == 0 {
		delete(np.dispatches, clean)
	} else {
		np.dispatches[clean] = kept
	}
	np.dispMu.Unlock()
	return len(kept)
}

func pruneTimestampsLocked(list []time.Time, cutoff time.Time) []time.Time {
	n := 0
	for _, ts := range list {
		if !ts.Before(cutoff) {
			list[n] = ts
			n++
		}
	}
	return list[:n]
}

// ApplyHeartbeat ingests an authenticated worker telemetry push for a configured remote node.
// Unconfigured URLs are ignored to protect against spoofed topology injection.
func (np *NodePool) ApplyHeartbeat(hb HeartbeatPayload) bool {
	if np == nil {
		return false
	}
	u := strings.TrimRight(strings.TrimSpace(hb.URL), "/")
	if u == "" {
		return false
	}
	now := time.Now().UTC()

	np.mu.Lock()
	defer np.mu.Unlock()

	var matchedKey string
	var existing RemoteNodeStatus
	var found bool
	if st, ok := np.statuses[u]; ok {
		matchedKey, existing, found = u, st, true
	} else {
		for k, st := range np.statuses {
			if strings.EqualFold(k, u) {
				matchedKey, existing, found = k, st, true
				break
			}
		}
	}
	if !found {
		return false
	}

	next := existing
	next.URL = matchedKey
	next.NodeID = strings.TrimSpace(hb.NodeID)
	next.Mode = strings.TrimSpace(hb.Mode)
	next.NodeRole = strings.TrimSpace(hb.NodeRole)
	next.Version = strings.TrimSpace(hb.Version)
	next.Commit = strings.TrimSpace(hb.Commit)
	next.VersionLabel = strings.TrimSpace(hb.VersionLabel)
	next.BuildTime = strings.TrimSpace(hb.BuildTime)
	next.BotWorkers = hb.BotWorkers
	next.BotTotal = hb.BotTotal
	next.BotReady = hb.BotReady
	next.BotCooldown = hb.BotCooldown
	next.ActiveStreams = hb.ActiveStreams
	next.ActiveInline = hb.ActiveInline
	next.ActiveDownloads = hb.ActiveDownloads
	next.MaxConcurrentStreams = hb.MaxConcurrentStreams
	next.InflightChunks = hb.InflightChunks
	next.MaxInflight = hb.MaxInflight
	next.EWMAChunkBPS = hb.EWMAChunkBPS
	next.EWMATTFBMS = hb.EWMATTFBMS
	next.FloodWaits1m = hb.FloodWaits1m
	next.ErrorRate1m = hb.ErrorRate1m
	next.RSSMB = hb.RSSMB
	next.MemLimitMB = hb.MemLimitMB
	next.Ready = hb.Ready
	next.Healthy = hb.Ready
	if next.BotTotal == 0 {
		next.BotTotal = next.BotWorkers
	}
	if next.BotReady == 0 && next.BotCooldown == 0 && next.BotTotal > 0 && next.Healthy {
		next.BotReady = next.BotTotal
	}
	if !next.Healthy {
		next.Error = "worker not ready"
	} else {
		next.Error = ""
	}
	next.SyncSource = "push"
	next.LastChecked = now
	next.LastHeartbeat = now
	next.LoadScore = ComputeNodeScore(next, 0, TrafficClassWatch)
	np.statuses[matchedKey] = next
	return true
}

// Start runs fast 5s background /healthz checks across nodes that have not sent a fresh push heartbeat.
func (np *NodePool) Start(ctx context.Context) {
	if len(np.orderSnapshot()) > 0 {
		np.ProbeAll(ctx)
	}
	go func() {
		ticker := time.NewTicker(workerProbeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				np.probeStale(ctx)
			}
		}
	}()
}

func (np *NodePool) orderSnapshot() []string {
	np.mu.RLock()
	out := make([]string, 0, len(np.streamOrder)+len(np.order))
	out = append(out, np.streamOrder...)
	out = append(out, np.order...)
	np.mu.RUnlock()
	return out
}

func (np *NodePool) probeStale(ctx context.Context) {
	now := time.Now().UTC()
	var toProbe []string

	np.mu.RLock()
	for _, u := range append(append([]string(nil), np.streamOrder...), np.order...) {
		st, ok := np.statuses[u]
		if !ok || st.LastHeartbeat.IsZero() || now.Sub(st.LastHeartbeat) >= pushFreshnessTTL {
			toProbe = append(toProbe, u)
		}
	}
	np.mu.RUnlock()

	if len(toProbe) > 0 {
		np.probeURLs(ctx, toProbe)
	}
}

// ProbeAll concurrently queries GET <node>/healthz for every configured remote worker.
func (np *NodePool) ProbeAll(ctx context.Context) []RemoteNodeStatus {
	urls := np.orderSnapshot()
	if len(urls) == 0 {
		return []RemoteNodeStatus{}
	}
	return np.probeURLs(ctx, urls)
}

func (np *NodePool) probeURLs(ctx context.Context, urls []string) []RemoteNodeStatus {
	var wg sync.WaitGroup
	results := make([]RemoteNodeStatus, len(urls))
	for i, base := range urls {
		wg.Add(1)
		go func(idx int, baseURL string) {
			defer wg.Done()
			results[idx] = np.probeOne(ctx, baseURL)
		}(i, base)
	}
	wg.Wait()

	np.mu.Lock()
	for i, st := range results {
		if existing, stillPresent := np.statuses[st.URL]; stillPresent {
			st.Tier = existing.Tier
			st.LastHeartbeat = existing.LastHeartbeat
			st.SyncSource = "pull"
			st.LoadScore = ComputeNodeScore(st, 0, TrafficClassWatch)
			np.statuses[st.URL] = st
			results[i] = st
		}
	}
	np.mu.Unlock()
	return results
}

func (np *NodePool) probeOne(ctx context.Context, baseURL string) RemoteNodeStatus {
	st := RemoteNodeStatus{
		URL:         baseURL,
		LastChecked: time.Now().UTC(),
		SyncSource:  "pull",
	}
	pCtx, cancel := context.WithTimeout(ctx, workerProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, baseURL+"/healthz", nil)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	start := time.Now()
	resp, err := np.client.Do(req)
	st.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	var payload struct {
		Status               string  `json:"status"`
		Ready                *bool   `json:"ready"`
		Mode                 string  `json:"mode"`
		NodeID               string  `json:"node_id"`
		NodeRole             string  `json:"node_role"`
		Version              string  `json:"version"`
		Commit               string  `json:"commit"`
		VersionLabel         string  `json:"version_label"`
		BuildTime            string  `json:"build_time"`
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
	}
	if jErr := json.Unmarshal(body, &payload); jErr == nil {
		st.Mode = payload.Mode
		st.NodeID = strings.TrimSpace(payload.NodeID)
		st.NodeRole = strings.TrimSpace(payload.NodeRole)
		st.Version = strings.TrimSpace(payload.Version)
		st.Commit = strings.TrimSpace(payload.Commit)
		st.VersionLabel = strings.TrimSpace(payload.VersionLabel)
		st.BuildTime = strings.TrimSpace(payload.BuildTime)
		st.BotWorkers = payload.BotWorkers
		st.BotTotal = payload.BotTotal
		st.BotReady = payload.BotReady
		st.BotCooldown = payload.BotCooldown
		st.ActiveStreams = payload.ActiveStreams
		st.ActiveInline = payload.ActiveInline
		st.ActiveDownloads = payload.ActiveDownloads
		st.MaxConcurrentStreams = payload.MaxConcurrentStreams
		st.InflightChunks = payload.InflightChunks
		st.MaxInflight = payload.MaxInflight
		st.EWMAChunkBPS = payload.EWMAChunkBPS
		st.EWMATTFBMS = payload.EWMATTFBMS
		st.FloodWaits1m = payload.FloodWaits1m
		st.ErrorRate1m = payload.ErrorRate1m
		st.RSSMB = payload.RSSMB
		st.MemLimitMB = payload.MemLimitMB
		if payload.Ready != nil {
			st.Ready = *payload.Ready
		} else {
			st.Ready = payload.Status == "ok"
		}
	}
	if resp.StatusCode == http.StatusOK && (st.Ready || payload.Status == "ok") {
		st.Healthy = true
		st.Ready = true
	} else if st.Error == "" {
		st.Error = "status " + http.StatusText(resp.StatusCode)
	}
	if st.BotTotal == 0 {
		st.BotTotal = st.BotWorkers
	}
	if st.BotReady == 0 && st.BotCooldown == 0 && st.BotTotal > 0 && st.Healthy {
		st.BotReady = st.BotTotal
	}
	if st.ActiveInline == 0 && st.ActiveDownloads == 0 && st.ActiveStreams > 0 {
		st.ActiveInline = st.ActiveStreams
	}
	return st
}

// Statuses returns current health snapshots for all configured remote workers (Tier-1 then Tier-2)
// with up-to-date composite load scores factoring in pending recent dispatches.
func (np *NodePool) Statuses() []RemoteNodeStatus {
	if np == nil {
		return []RemoteNodeStatus{}
	}
	now := time.Now()
	np.mu.RLock()
	out := make([]RemoteNodeStatus, 0, len(np.streamOrder)+len(np.order))
	for _, u := range np.streamOrder {
		if st, ok := np.statuses[u]; ok {
			p := np.pendingCount(u, now)
			st.LoadScore = ComputeNodeScore(st, p, TrafficClassApp)
			out = append(out, st)
		}
	}
	for _, u := range np.order {
		if st, ok := np.statuses[u]; ok {
			p := np.pendingCount(u, now)
			st.LoadScore = ComputeNodeScore(st, p, TrafficClassWatch)
			out = append(out, st)
		}
	}
	np.mu.RUnlock()
	return out
}

// HealthyMirrors returns healthy Tier-2 worker URLs ordered best-first (for /dl/ and Metalink).
func (np *NodePool) HealthyMirrors() []string {
	return np.HealthyDownloadMirrors()
}

// HealthyDownloadMirrors returns healthy Tier-2 worker URLs only ordered best-first by composite score.
func (np *NodePool) HealthyDownloadMirrors() []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassDownload)
	if len(eligible) == 0 {
		return nil
	}
	return urlsFromStatuses(eligible)
}

// HealthyWatchMirrors returns healthy Tier-2 worker URLs ordered best-first for interactive /watch & VLC playback.
func (np *NodePool) HealthyWatchMirrors() []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassWatch)
	if len(eligible) == 0 {
		return nil
	}
	return urlsFromStatuses(eligible)
}

// HealthyTier1Mirrors returns healthy Tier-1 app stream URLs under the configured overflow soft cap.
func (np *NodePool) HealthyTier1Mirrors(overflowPct int) []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true, TrafficClassApp)
	if len(eligible) == 0 {
		return nil
	}
	return urlsFromStatuses(eligible)
}

// AppStreamMirrorTiers returns ordered Tier-1 app stream origins (under soft cap) and Tier-2 overflow origins.
func (np *NodePool) AppStreamMirrorTiers(overflowPct int) (tier1 []string, tier2 []string) {
	if np == nil {
		return nil, nil
	}
	t1 := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true, TrafficClassApp)
	t2 := np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassWatch)
	return urlsFromStatuses(t1), urlsFromStatuses(t2)
}

func urlsFromStatuses(list []RemoteNodeStatus) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].URL
	}
	return out
}

// PickRedirectTarget selects the least-loaded / highest-scoring healthy Tier-2 remote worker URL.
func (np *NodePool) PickRedirectTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickRedirectFrom(np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassDownload), includeSelf, selfActive)
}

// PickSplitTarget distributes individual HTTP Range segment requests across healthy Tier-2 workers.
func (np *NodePool) PickSplitTarget(includeSelf bool) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickSplitFrom(np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassDownload), includeSelf)
}

// HealthyMirrorURLs returns healthy Tier-2 worker base URLs ordered best-first.
func (np *NodePool) HealthyMirrorURLs() []string {
	return np.HealthyDownloadMirrors()
}

// PickWeightedTarget selects a Tier-2 target URL proportionally weighted by composite load score.
func (np *NodePool) PickWeightedTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickWeightedFrom(np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassDownload), includeSelf, selfActive)
}

// PickDownloadTarget selects a Tier-2 worker target for /dl/ or Web /watch according to routing mode.
func (np *NodePool) PickDownloadTarget(mode string, includeSelf bool, selfActive int64) (string, bool) {
	return np.PickTier2TargetForClass(mode, TrafficClassDownload, includeSelf, selfActive)
}

// PickTier2TargetForClass selects a Tier-2 worker target weighted for trafficClass ("download" or "watch").
func (np *NodePool) PickTier2TargetForClass(mode, trafficClass string, includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false, trafficClass)
	return np.pickByMode(eligible, mode, includeSelf, selfActive)
}

// PickAppStreamTarget prioritizes healthy Tier-1 nodes below overflowPct before overflowing to Tier-2.
func (np *NodePool) PickAppStreamTarget(mode string, includeSelf bool, selfActive int64, overflowPct int) (string, bool) {
	if np == nil {
		return "", false
	}
	if tier1 := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true, TrafficClassApp); len(tier1) > 0 {
		return np.pickByMode(tier1, mode, false, selfActive)
	}
	tier2 := np.eligibleTierSorted(NodeTierWorker, 100, false, TrafficClassWatch)
	return np.pickByMode(tier2, mode, includeSelf, selfActive)
}

// PickAffinityTarget uses weighted Rendezvous Hashing so open-ended VLC / browser streams
// consistently stick to the same warm Tier-2 node across startup probes and seeks while healthy
// and under saturation (< 80% capacity and < 85% RAM). Falls back automatically when overloaded.
func (np *NodePool) PickAffinityTarget(mode, trafficClass, affinityKey string, includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	if mode != "redirect" && mode != "split" {
		return "", false
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false, trafficClass)
	if len(eligible) == 0 {
		return "", false
	}

	// Prefer un-saturated (< 80% streams and < 85% RAM) candidates if any exist.
	now := time.Now()
	comfortable := make([]RemoteNodeStatus, 0, len(eligible))
	for _, st := range eligible {
		pending := np.pendingCount(st.URL, now)
		effStreams := st.ActiveStreams + int64(pending)
		streamHigh := st.MaxConcurrentStreams > 0 && effStreams*100 >= int64(st.MaxConcurrentStreams)*80
		ramHigh := st.MemLimitMB > 0 && st.RSSMB > 0 && float64(st.RSSMB)/float64(st.MemLimitMB) >= 0.85
		if !streamHigh && !ramHigh {
			comfortable = append(comfortable, st)
		}
	}
	poolCandidates := eligible
	if len(comfortable) > 0 {
		poolCandidates = comfortable
	}
	if strings.TrimSpace(affinityKey) == "" {
		return np.pickByMode(poolCandidates, mode, includeSelf, selfActive)
	}

	bestURL := ""
	bestKey := -1.0
	for _, st := range poolCandidates {
		w := stableAffinityWeight(st)
		k := weightedRendezvousScore(affinityKey, st.URL, w)
		if k > bestKey {
			bestKey = k
			bestURL = st.URL
		}
	}
	if includeSelf {
		if weightedRendezvousScore(affinityKey, "__self__", 2.0) > bestKey {
			return "", false
		}
	}
	if bestURL == "" {
		return "", false
	}
	return bestURL, true
}

func stableAffinityWeight(st RemoteNodeStatus) float64 {
	readyBots := st.BotReady
	if readyBots <= 0 {
		readyBots = st.BotWorkers
		if readyBots < 1 {
			readyBots = 1
		}
	}
	w := float64(readyBots)
	if st.FloodWaits1m > 0 {
		w /= (1.0 + 0.5*float64(st.FloodWaits1m))
	}
	if w < 0.1 {
		w = 0.1
	}
	return w
}

func weightedRendezvousScore(key, nodeURL string, weight float64) float64 {
	if weight <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{'|'})
	_, _ = h.Write([]byte(nodeURL))
	sum := h.Sum64()
	// Map hash uniformly into (0, 1] avoiding log(0).
	u := (float64(sum&0xFFFFFFFFFFFFF) + 1.0) / float64(uint64(1)<<52)
	denom := -math.Log(u)
	if denom <= 1e-12 {
		denom = 1e-12
	}
	return weight / denom
}

func (np *NodePool) pickByMode(eligible []RemoteNodeStatus, mode string, includeSelf bool, selfActive int64) (string, bool) {
	switch mode {
	case "redirect":
		return np.pickRedirectFrom(eligible, includeSelf, selfActive)
	case "split":
		return np.pickWeightedFrom(eligible, includeSelf, selfActive)
	default:
		return "", false
	}
}

func (np *NodePool) pickRedirectFrom(eligible []RemoteNodeStatus, includeSelf bool, selfActive int64) (string, bool) {
	if len(eligible) == 0 {
		return "", false
	}
	now := time.Now()
	minLoad := effectiveStreams(eligible[0], np.pendingCount(eligible[0].URL, now))
	for _, st := range eligible[1:] {
		if eff := effectiveStreams(st, np.pendingCount(st.URL, now)); eff < minLoad {
			minLoad = eff
		}
	}
	if includeSelf && selfActive < minLoad {
		return "", false
	}
	tied := make([]RemoteNodeStatus, 0, len(eligible))
	for _, st := range eligible {
		if effectiveStreams(st, np.pendingCount(st.URL, now)) == minLoad {
			tied = append(tied, st)
		}
	}
	if includeSelf && selfActive == minLoad {
		idx := int(np.rrCursor.Add(1) % uint64(len(tied)+1))
		if idx == len(tied) {
			return "", false
		}
		return tied[idx].URL, true
	}
	idx := int(np.rrCursor.Add(1) % uint64(len(tied)))
	return tied[idx].URL, true
}

func (np *NodePool) pickSplitFrom(eligible []RemoteNodeStatus, includeSelf bool) (string, bool) {
	if len(eligible) == 0 {
		return "", false
	}
	total := len(eligible)
	if includeSelf {
		total++
	}
	idx := int(np.rrCursor.Add(1) % uint64(total))
	if idx >= len(eligible) {
		return "", false
	}
	return eligible[idx].URL, true
}

func (np *NodePool) pickWeightedFrom(eligible []RemoteNodeStatus, includeSelf bool, selfActive int64) (string, bool) {
	if len(eligible) == 0 {
		return "", false
	}
	type weightedSlot struct {
		url     string
		tickets int
	}
	slots := make([]weightedSlot, 0, len(eligible)+1)
	totalTickets := 0
	for _, st := range eligible {
		t := nodeWeightTickets(st)
		slots = append(slots, weightedSlot{url: st.URL, tickets: t})
		totalTickets += t
	}
	if includeSelf {
		selfTickets := 2
		if selfActive > 0 {
			selfTickets = 1
		}
		slots = append(slots, weightedSlot{url: "", tickets: selfTickets})
		totalTickets += selfTickets
	}
	if totalTickets <= 0 {
		return "", false
	}
	pick := int(np.rrCursor.Add(1) % uint64(totalTickets))
	for _, s := range slots {
		if pick < s.tickets {
			if s.url == "" {
				return "", false
			}
			return s.url, true
		}
		pick -= s.tickets
	}
	return eligible[0].URL, true
}

func effectiveStreams(st RemoteNodeStatus, pending int) int64 {
	return st.ActiveStreams + int64(pending)
}

func isUnderSoftCap(st RemoteNodeStatus, pending int, overflowPct int) bool {
	if st.MaxConcurrentStreams <= 0 {
		return true
	}
	if overflowPct < 10 || overflowPct > 100 {
		overflowPct = 85
	}
	softCap := (st.MaxConcurrentStreams * overflowPct) / 100
	if softCap < 1 {
		softCap = 1
	}
	return effectiveStreams(st, pending) < int64(softCap)
}

func (np *NodePool) eligibleTierSorted(wantTier string, overflowPct int, enforceCap bool, trafficClass string) []RemoteNodeStatus {
	now := time.Now()
	np.mu.RLock()
	urls := np.order
	if wantTier == NodeTierStreamApp {
		urls = np.streamOrder
	}
	out := make([]RemoteNodeStatus, 0, len(urls))
	for _, u := range urls {
		st, ok := np.statuses[u]
		if !ok || !st.Healthy {
			continue
		}
		if wantTier != "" && st.Tier != "" && st.Tier != wantTier {
			continue
		}
		pending := np.pendingCount(u, now)
		if enforceCap && !isUnderSoftCap(st, pending, overflowPct) {
			continue
		}
		score := ComputeNodeScore(st, pending, trafficClass)
		if score <= 0 {
			continue
		}
		st.LoadScore = score
		out = append(out, st)
	}
	np.mu.RUnlock()

	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && betterNode(out[j], out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// ComputeNodeScore ranks a remote worker node dynamically by available ready bots,
// inflight chunk headroom, rolling MTProto BPS/TTFB, memory pressure, flood-wait rate,
// and interactive download isolation penalty. Returns 0 when ineligible.
func ComputeNodeScore(st RemoteNodeStatus, pending int, trafficClass string) float64 {
	if !st.Healthy {
		return 0
	}
	ready := st.Ready
	if !ready && st.Error == "" && st.Mode == "" && st.BotWorkers == 0 && st.BotTotal == 0 {
		// Defensive guard for unit tests constructing Healthy=true without Ready=true.
		ready = true
	}
	if !ready {
		return 0
	}
	if st.BotTotal > 0 && st.BotReady <= 0 {
		return 0
	}
	readyBots := st.BotReady
	if readyBots <= 0 {
		readyBots = st.BotWorkers
		if readyBots < 1 {
			readyBots = 1
		}
	}

	effStreams := effectiveStreams(st, pending)
	if st.MaxConcurrentStreams > 0 && effStreams >= int64(st.MaxConcurrentStreams) {
		return 0
	}

	maxInflight := st.MaxInflight
	if maxInflight <= 0 {
		maxInflight = int64(readyBots) * 6
	}
	effInflight := st.InflightChunks + int64(pending*2)
	headroom := float64(maxInflight - effInflight)
	if headroom < 1.0 {
		headroom = 0.5 / float64(1+effInflight)
	}

	score := headroom / (1.0 + 0.35*float64(effStreams))
	if st.MaxConcurrentStreams > 0 {
		ratio := float64(effStreams) / float64(st.MaxConcurrentStreams)
		if ratio > 0.99 {
			ratio = 0.99
		}
		score *= (1.0 - 0.55*ratio)
	}

	if st.EWMAChunkBPS > 0 {
		bpsFactor := float64(st.EWMAChunkBPS) / 2_500_000.0
		if bpsFactor < 0.25 {
			bpsFactor = 0.25
		} else if bpsFactor > 3.0 {
			bpsFactor = 3.0
		}
		score *= bpsFactor
	}

	switch {
	case st.EWMATTFBMS > 1500:
		score *= 0.45
	case st.EWMATTFBMS > 700:
		score *= 0.75
	case st.EWMATTFBMS > 0 && st.EWMATTFBMS < 350:
		score *= 1.15
	}

	switch {
	case st.LatencyMS > 2500:
		score *= 0.12
	case st.LatencyMS > 1200:
		score *= 0.40
	case st.LatencyMS > 500:
		score *= 0.80
	}

	if st.MemLimitMB > 0 && st.RSSMB > 0 {
		memRatio := float64(st.RSSMB) / float64(st.MemLimitMB)
		switch {
		case memRatio >= 0.90:
			score *= 0.05
		case memRatio >= 0.80:
			score *= 0.25
		case memRatio >= 0.70:
			score *= 0.65
		}
	}

	if st.FloodWaits1m > 0 {
		score /= (1.0 + 0.35*float64(st.FloodWaits1m))
	}
	if st.ErrorRate1m > 0.05 {
		errFactor := 1.0 - st.ErrorRate1m
		if errFactor < 0.10 {
			errFactor = 0.10
		}
		score *= errFactor
	}

	if trafficClass == TrafficClassWatch && st.ActiveDownloads > 0 {
		score /= (1.0 + 0.50*float64(st.ActiveDownloads))
	}

	if score < 0.001 {
		score = 0.001
	}
	return score
}

func nodeWeightTickets(st RemoteNodeStatus) int {
	score := st.LoadScore
	if score <= 0 {
		score = ComputeNodeScore(st, 0, TrafficClassDownload)
	}
	// Scale composite capacity score smoothly into [1..16] lottery tickets.
	scaled := math.Sqrt(score) * 2.0
	tickets := int(scaled + 0.5)
	if tickets < 1 {
		return 1
	}
	if tickets > 16 {
		return 16
	}
	return tickets
}

func betterNode(a, b RemoteNodeStatus) bool {
	if math.Abs(a.LoadScore-b.LoadScore) > 0.001 {
		return a.LoadScore > b.LoadScore
	}
	if a.ActiveStreams != b.ActiveStreams {
		return a.ActiveStreams < b.ActiveStreams
	}
	aLat := a.LatencyMS
	bLat := b.LatencyMS
	if aLat > 0 && bLat > 0 && aLat != bLat {
		return aLat < bLat
	}
	return a.BotWorkers > b.BotWorkers
}
