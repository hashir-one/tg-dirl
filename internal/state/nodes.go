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
)

// RemoteNodeStatus represents the latest health probe snapshot of a remote worker URL.
type RemoteNodeStatus struct {
	URL           string    `json:"url"`
	Healthy       bool      `json:"healthy"`
	Ready         bool      `json:"ready"`
	Mode          string    `json:"mode"`
	Version       string    `json:"version,omitempty"`
	Commit        string    `json:"commit,omitempty"`
	VersionLabel  string    `json:"version_label,omitempty"`
	BuildTime     string    `json:"build_time,omitempty"`
	BotWorkers    int       `json:"bot_workers"`
	ActiveStreams int64     `json:"active_streams"`
	LatencyMS     int64     `json:"latency_ms"`
	LastChecked   time.Time `json:"last_checked,omitempty"`
	Error         string    `json:"error,omitempty"`
}

// NodePool tracks optional remote tg-dirl HTTP worker URLs for mirror/redirect offloading.
type NodePool struct {
	selfBaseURLFn func() string
	client        *http.Client

	mu       sync.RWMutex
	order    []string
	statuses map[string]RemoteNodeStatus
	rrCursor atomic.Uint64
}

// NewNodePool initializes a NodePool using selfBaseURLFn to prevent redirect loops.
func NewNodePool(selfBaseURLFn func() string, initialURLs []string) *NodePool {
	np := &NodePool{
		selfBaseURLFn: selfBaseURLFn,
		client:        &http.Client{Timeout: workerProbeTimeout},
		statuses:      make(map[string]RemoteNodeStatus),
	}
	np.SetNodes(initialURLs)
	return np
}

// SetNodes replaces the tracked remote worker URL list and clears removed entries.
func (np *NodePool) SetNodes(rawURLs []string) {
	self := ""
	if np.selfBaseURLFn != nil {
		self = strings.TrimRight(strings.TrimSpace(np.selfBaseURLFn()), "/")
	}

	seen := make(map[string]struct{}, len(rawURLs))
	nextOrder := make([]string, 0, len(rawURLs))
	for _, u := range rawURLs {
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
		nextOrder = append(nextOrder, u)
	}

	np.mu.Lock()
	nextMap := make(map[string]RemoteNodeStatus, len(nextOrder))
	for _, u := range nextOrder {
		if existing, ok := np.statuses[u]; ok {
			nextMap[u] = existing
		} else {
			nextMap[u] = RemoteNodeStatus{URL: u}
		}
	}
	np.order = nextOrder
	np.statuses = nextMap
	np.mu.Unlock()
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
	out := make([]string, len(np.order))
	copy(out, np.order)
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
		if _, stillPresent := np.statuses[st.URL]; stillPresent {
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
		BotWorkers    int    `json:"bot_workers"`
		ActiveStreams int64  `json:"active_streams"`
	}
	if jErr := json.Unmarshal(body, &payload); jErr == nil {
		st.Mode = payload.Mode
		st.Version = strings.TrimSpace(payload.Version)
		st.Commit = strings.TrimSpace(payload.Commit)
		st.VersionLabel = strings.TrimSpace(payload.VersionLabel)
		st.BuildTime = strings.TrimSpace(payload.BuildTime)
		st.BotWorkers = payload.BotWorkers
		st.ActiveStreams = payload.ActiveStreams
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

// Statuses returns current health snapshots for all configured remote workers.
func (np *NodePool) Statuses() []RemoteNodeStatus {
	if np == nil {
		return []RemoteNodeStatus{}
	}
	np.mu.RLock()
	defer np.mu.RUnlock()
	out := make([]RemoteNodeStatus, 0, len(np.order))
	for _, u := range np.order {
		if st, ok := np.statuses[u]; ok {
			out = append(out, st)
		}
	}
	return out
}

// HealthyMirrors returns healthy remote worker URLs ordered least-loaded first.
func (np *NodePool) HealthyMirrors() []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleSorted()
	out := make([]string, len(eligible))
	for i := range eligible {
		out[i] = eligible[i].URL
	}
	return out
}

// PickRedirectTarget selects the least-loaded healthy remote worker URL.
// When includeSelf is true and selfActive <= the best remote node's ActiveStreams, it returns ("", false)
// so the caller serves locally.
func (np *NodePool) PickRedirectTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	eligible := np.eligibleSorted()
	if len(eligible) == 0 {
		return "", false
	}

	// Tie-break across nodes sharing the minimum active stream count via round-robin cursor.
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

// PickSplitTarget distributes individual HTTP Range segment requests across all
// healthy remote workers (and self when includeSelf is true) in strict round-robin
// order so bursty multi-thread downloaders (FDM/IDM) split evenly across nodes.
func (np *NodePool) PickSplitTarget(includeSelf bool) (string, bool) {
	if np == nil {
		return "", false
	}
	eligible := np.eligibleSorted()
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

// HealthyMirrorURLs returns healthy remote worker base URLs ordered best-first by
// active stream load, probe latency, and bot worker capacity.
func (np *NodePool) HealthyMirrorURLs() []string {
	if np == nil {
		return nil
	}
	eligible := np.eligibleSorted()
	if len(eligible) == 0 {
		return nil
	}
	out := make([]string, len(eligible))
	for i := range eligible {
		out[i] = eligible[i].URL
	}
	return out
}

// PickWeightedTarget selects a target URL proportionally weighted by worker bot
// capacity, active stream load, and observed probe latency while avoiding slow nodes.
func (np *NodePool) PickWeightedTarget(includeSelf bool, selfActive int64) (string, bool) {
	if np == nil {
		return "", false
	}
	eligible := np.eligibleSorted()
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

func (np *NodePool) eligibleSorted() []RemoteNodeStatus {
	np.mu.RLock()
	out := make([]RemoteNodeStatus, 0, len(np.order))
	for _, u := range np.order {
		st, ok := np.statuses[u]
		if !ok || !st.Healthy {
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
