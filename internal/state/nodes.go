package state

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	workerProbeTimeout  = 4 * time.Second
	workerProbeInterval = 20 * time.Second

	NodeTierWorker    = "worker"
	NodeTierStreamApp = "stream_app"
)

// RemoteNodeStatus represents the latest health probe snapshot of a remote worker URL.
type RemoteNodeStatus struct {
	URL                  string    `json:"url"`
	Tier                 string    `json:"tier,omitempty"`
	NodeRole             string    `json:"node_role,omitempty"`
	Healthy              bool      `json:"healthy"`
	Ready                bool      `json:"ready"`
	Mode                 string    `json:"mode"`
	Version              string    `json:"version,omitempty"`
	Commit               string    `json:"commit,omitempty"`
	VersionLabel         string    `json:"version_label,omitempty"`
	BuildTime            string    `json:"build_time,omitempty"`
	BotWorkers           int       `json:"bot_workers"`
	ActiveStreams        int64     `json:"active_streams"`
	MaxConcurrentStreams int       `json:"max_concurrent_streams,omitempty"`
	LatencyMS            int64     `json:"latency_ms"`
	LastChecked          time.Time `json:"last_checked,omitempty"`
	Error                string    `json:"error,omitempty"`
}

// NodePool tracks optional remote tg-dirl HTTP worker URLs for tiered mirror/redirect offloading.
type NodePool struct {
	selfBaseURLFn func() string
	client        *http.Client

	mu          sync.RWMutex
	streamOrder []string // Tier-1 AuroraPlay app stream nodes
	order       []string // Tier-2 download + overflow nodes
	statuses    map[string]RemoteNodeStatus
	rrCursor    atomic.Uint64
}

// NewNodePool initializes a NodePool for Tier-2 worker URLs.
func NewNodePool(selfBaseURLFn func() string, initialURLs []string) *NodePool {
	return NewTieredNodePool(selfBaseURLFn, nil, initialURLs)
}

// NewTieredNodePool initializes a NodePool separating Tier-1 app stream nodes from Tier-2 download/overflow nodes.
func NewTieredNodePool(selfBaseURLFn func() string, streamURLs, workerURLs []string) *NodePool {
	np := &NodePool{
		selfBaseURLFn: selfBaseURLFn,
		client:        &http.Client{Timeout: workerProbeTimeout},
		statuses:      make(map[string]RemoteNodeStatus),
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

// Start runs background periodic /healthz checks across configured remote nodes until ctx is canceled.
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
				if len(np.orderSnapshot()) > 0 {
					np.ProbeAll(ctx)
				}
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

// ProbeAll concurrently queries GET <node>/healthz for every configured remote worker.
func (np *NodePool) ProbeAll(ctx context.Context) []RemoteNodeStatus {
	urls := np.orderSnapshot()
	if len(urls) == 0 {
		return []RemoteNodeStatus{}
	}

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
	for _, st := range results {
		if existing, stillPresent := np.statuses[st.URL]; stillPresent {
			st.Tier = existing.Tier
			np.statuses[st.URL] = st
		}
	}
	np.mu.Unlock()
	return results
}

func (np *NodePool) probeOne(ctx context.Context, baseURL string) RemoteNodeStatus {
	st := RemoteNodeStatus{
		URL:         baseURL,
		LastChecked: time.Now().UTC(),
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
		Status        string `json:"status"`
		Ready         *bool  `json:"ready"`
		Mode          string `json:"mode"`
		Version       string `json:"version"`
		Commit        string `json:"commit"`
		VersionLabel  string `json:"version_label"`
		BuildTime     string `json:"build_time"`
		BotWorkers           int    `json:"bot_workers"`
		ActiveStreams        int64  `json:"active_streams"`
		MaxConcurrentStreams int    `json:"max_concurrent_streams"`
		NodeRole             string `json:"node_role"`
	}
	if jErr := json.Unmarshal(body, &payload); jErr == nil {
		st.Mode = payload.Mode
		st.NodeRole = strings.TrimSpace(payload.NodeRole)
		st.Version = strings.TrimSpace(payload.Version)
		st.Commit = strings.TrimSpace(payload.Commit)
		st.VersionLabel = strings.TrimSpace(payload.VersionLabel)
		st.BuildTime = strings.TrimSpace(payload.BuildTime)
		st.BotWorkers = payload.BotWorkers
		st.ActiveStreams = payload.ActiveStreams
		st.MaxConcurrentStreams = payload.MaxConcurrentStreams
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
	return st
}

// Statuses returns current health snapshots for all configured remote workers (Tier-1 then Tier-2).
func (np *NodePool) Statuses() []RemoteNodeStatus {
	if np == nil {
		return []RemoteNodeStatus{}
	}
	np.mu.RLock()
	defer np.mu.RUnlock()
	out := make([]RemoteNodeStatus, 0, len(np.streamOrder)+len(np.order))
	for _, u := range np.streamOrder {
		if st, ok := np.statuses[u]; ok {
			out = append(out, st)
		}
	}
	for _, u := range np.order {
		if st, ok := np.statuses[u]; ok {
			out = append(out, st)
		}
	}
	return out
}

// HealthyMirrors returns healthy Tier-2 worker URLs ordered least-loaded first (for /dl/ and Metalink).
func (np *NodePool) HealthyMirrors() []string {
	return np.HealthyDownloadMirrors()
}

// HealthyDownloadMirrors returns healthy Tier-2 worker URLs only (excludes Tier-1 app stream nodes).
func (np *NodePool) HealthyDownloadMirrors() []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false)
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
	eligible := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true)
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
	t1 := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true)
	t2 := np.eligibleTierSorted(NodeTierWorker, 100, false)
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

// PickRedirectTarget selects the least-loaded healthy Tier-2 remote worker URL.
func (np *NodePool) PickRedirectTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickRedirectFrom(np.eligibleTierSorted(NodeTierWorker, 100, false), includeSelf, selfActive)
}

// PickSplitTarget distributes individual HTTP Range segment requests across healthy Tier-2 workers.
func (np *NodePool) PickSplitTarget(includeSelf bool) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickSplitFrom(np.eligibleTierSorted(NodeTierWorker, 100, false), includeSelf)
}

// HealthyMirrorURLs returns healthy Tier-2 worker base URLs ordered best-first by active streams, latency, and bots.
func (np *NodePool) HealthyMirrorURLs() []string {
	return np.HealthyDownloadMirrors()
}

// PickWeightedTarget selects a Tier-2 target URL proportionally weighted by capacity, load, and latency.
func (np *NodePool) PickWeightedTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	return np.pickWeightedFrom(np.eligibleTierSorted(NodeTierWorker, 100, false), includeSelf, selfActive)
}

// PickDownloadTarget selects a Tier-2 worker target for /dl/ or Web /watch according to routing mode.
func (np *NodePool) PickDownloadTarget(mode string, includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	eligible := np.eligibleTierSorted(NodeTierWorker, 100, false)
	return np.pickByMode(eligible, mode, includeSelf, selfActive)
}

// PickAppStreamTarget prioritizes healthy Tier-1 nodes below overflowPct before overflowing to Tier-2.
func (np *NodePool) PickAppStreamTarget(mode string, includeSelf bool, selfActive int64, overflowPct int) (string, bool) {
	if np == nil {
		return "", false
	}
	if tier1 := np.eligibleTierSorted(NodeTierStreamApp, overflowPct, true); len(tier1) > 0 {
		return np.pickByMode(tier1, mode, false, selfActive)
	}
	tier2 := np.eligibleTierSorted(NodeTierWorker, 100, false)
	return np.pickByMode(tier2, mode, includeSelf, selfActive)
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
	minLoad := eligible[0].ActiveStreams
	if includeSelf && selfActive < minLoad {
		return "", false
	}
	tied := make([]RemoteNodeStatus, 0, len(eligible))
	for _, st := range eligible {
		if st.ActiveStreams == minLoad {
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

func isUnderSoftCap(st RemoteNodeStatus, overflowPct int) bool {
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
	return st.ActiveStreams < int64(softCap)
}

func (np *NodePool) eligibleTierSorted(wantTier string, overflowPct int, enforceCap bool) []RemoteNodeStatus {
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
		if enforceCap && !isUnderSoftCap(st, overflowPct) {
			continue
		}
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

func nodeWeightTickets(st RemoteNodeStatus) int {
	bots := st.BotWorkers
	if bots < 1 {
		bots = 1
	}
	score := float64(bots) / (1.0 + float64(st.ActiveStreams))
	switch {
	case st.LatencyMS > 2500:
		score *= 0.1
	case st.LatencyMS > 1200:
		score *= 0.35
	case st.LatencyMS > 500:
		score *= 0.75
	}
	tickets := int(score + 0.5)
	if tickets < 1 {
		return 1
	}
	if tickets > 12 {
		return 12
	}
	return tickets
}

func betterNode(a, b RemoteNodeStatus) bool {
	if a.ActiveStreams != b.ActiveStreams {
		return a.ActiveStreams < b.ActiveStreams
	}
	aLat := a.LatencyMS
	bLat := b.LatencyMS
	if aLat > 0 && bLat > 0 && aLat != bLat {
		return aLat < bLat
	}
	if a.BotWorkers != b.BotWorkers {
		return a.BotWorkers > b.BotWorkers
	}
	return false
}
