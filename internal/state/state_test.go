package state

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/db"
)

func TestStoreRecentFilesBandwidthAndLogs(t *testing.T) {
	sink := NewLogSink(zap.DebugLevel)
	log := zap.New(sink)
	log.Named("sub").Info("worker connected", zap.String("worker", "user-1"))
	log.Warn("transient warning", zap.Int("code", 420))

	entries := sink.Entries("all", 10)
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(entries))
	}
	if entries[0].Level != "warn" || entries[1].Logger != "sub" {
		t.Fatalf("unexpected log order/fields: %+v", entries)
	}
	if warnOnly := sink.Entries("warn", 10); len(warnOnly) != 1 {
		t.Fatalf("expected 1 warn entry, got %d", len(warnOnly))
	}

	tmp := t.TempDir()
	st := NewStore(tmp, sink)
	st.RecordFile(RecentFile{
		MsgID:    101,
		Token:    "tok101",
		FileName: "demo.mkv",
		Size:     12345,
		MimeType: "video/x-matroska",
	})
	st.IncrementDownload(101)
	files := st.ListFiles()
	if len(files) != 1 || files[0].Downloads != 1 {
		t.Fatalf("unexpected files list: %+v", files)
	}

	now := time.Unix(1_700_000_010, 0)
	st.Bandwidth.nowFn = func() time.Time { return now }
	st.Bandwidth.Record(3 * 1024 * 1024)
	pts, avg := st.Bandwidth.Series(5)
	if len(pts) != 5 || pts[4].Bytes != 3*1024*1024 || avg <= 0 {
		t.Fatalf("unexpected bandwidth series=%+v avg=%v", pts, avg)
	}
}

func TestNodePoolLeastLoadedAndLoopGuard(t *testing.T) {
	np := NewNodePool(func() string { return "https://main.example" }, []string{
		"https://main.example/",
		"https://worker-a.example/",
		"https://worker-b.example",
	})

	statuses := np.Statuses()
	if len(statuses) != 2 {
		t.Fatalf("expected main.example filtered out and 2 workers tracked, got %d", len(statuses))
	}

	np.mu.Lock()
	np.statuses["https://worker-a.example"] = RemoteNodeStatus{
		URL:           "https://worker-a.example",
		Healthy:       true,
		Ready:         true,
		ActiveStreams: 4,
	}
	np.statuses["https://worker-b.example"] = RemoteNodeStatus{
		URL:           "https://worker-b.example",
		Healthy:       true,
		Ready:         true,
		ActiveStreams: 1,
	}
	np.mu.Unlock()

	// Redirect routes to least-loaded worker-b.
	target, ok := np.PickRedirectTarget(false, 0)
	if !ok || target != "https://worker-b.example" {
		t.Fatalf("expected least-loaded worker-b, got %q ok=%v", target, ok)
	}

	// PickSplitTarget must distribute evenly round-robin across eligible nodes + self.
	counts := map[string]int{}
	for i := 0; i < 9; i++ {
		tgt, picked := np.PickSplitTarget(true)
		if !picked {
			tgt = "self"
		}
		counts[tgt]++
	}
	if counts["https://worker-a.example"] != 3 || counts["https://worker-b.example"] != 3 || counts["self"] != 3 {
		t.Fatalf("expected 3/3/3 round-robin split, got %+v", counts)
	}

	// Verify ProbeAll decodes remote /healthz bot_workers and active_streams.
	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":9,"active_streams":2,"secret_fingerprint":"abc123"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer workerSrv.Close()

	np2 := NewNodePool(func() string { return "https://main.example" }, []string{workerSrv.URL})
	np2.ProbeAll(context.Background())
	probed := np2.Statuses()
	if len(probed) != 1 || !probed[0].Healthy || !probed[0].Ready || probed[0].BotWorkers != 9 || probed[0].ActiveStreams != 2 || probed[0].Mode != "worker" {
		t.Fatalf("unexpected probed worker status: %+v", probed)
	}

	// Verify PickWeightedTarget and HealthyMirrorURLs prefer fast high-capacity workers over slow ones.
	np3 := NewNodePool(func() string { return "https://main.example" }, []string{
		"https://slow.example",
		"https://fast.example",
	})
	np3.mu.Lock()
	np3.statuses["https://slow.example"] = RemoteNodeStatus{
		URL: "https://slow.example", Healthy: true, Ready: true, BotWorkers: 4, ActiveStreams: 2, LatencyMS: 3200,
	}
	np3.statuses["https://fast.example"] = RemoteNodeStatus{
		URL: "https://fast.example", Healthy: true, Ready: true, BotWorkers: 10, ActiveStreams: 0, LatencyMS: 180,
	}
	np3.mu.Unlock()

	mirrors := np3.HealthyMirrorURLs()
	if len(mirrors) != 2 || mirrors[0] != "https://fast.example" {
		t.Fatalf("expected fast worker ordered first in HealthyMirrorURLs, got %+v", mirrors)
	}
	wCounts := map[string]int{}
	for i := 0; i < 20; i++ {
		tgt, picked := np3.PickWeightedTarget(false, 0)
		if !picked {
			tgt = "self"
		}
		wCounts[tgt]++
	}
	if wCounts["https://fast.example"] <= wCounts["https://slow.example"] {
		t.Fatalf("expected fast worker to receive majority of weighted traffic, got %+v", wCounts)
	}
}

func TestKeepAlivePingerSweep(t *testing.T) {
	var okHits, errHits atomic.Int32
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && r.Header.Get("User-Agent") == "tg-dirl-keepalive/1.0" {
			okHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer okSrv.Close()

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		errHits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer errSrv.Close()

	kp := NewKeepAlivePinger(true, 180, []string{okSrv.URL + "/", errSrv.URL}, zap.NewNop())
	statuses := kp.PingNow(context.Background())
	if len(statuses) != 2 {
		t.Fatalf("expected 2 keepalive statuses, got %d", len(statuses))
	}
	if !statuses[0].OK || statuses[0].StatusCode != 200 || statuses[0].SuccessCount != 1 || okHits.Load() != 1 {
		t.Fatalf("unexpected healthy keepalive status: %+v okHits=%d", statuses[0], okHits.Load())
	}
	if statuses[1].OK || statuses[1].StatusCode != 503 || statuses[1].FailCount != 1 || errHits.Load() != 1 {
		t.Fatalf("unexpected failing keepalive status: %+v errHits=%d", statuses[1], errHits.Load())
	}

	// Verify Start(ctx) performs initial ping promptly without waiting full interval.
	autoHitsBefore := okHits.Load()
	autoKP := NewKeepAlivePinger(true, 240, []string{okSrv.URL}, zap.NewNop())
	autoKP.initialDelay = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	autoKP.Start(ctx)
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if okHits.Load() > autoHitsBefore {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if okHits.Load() <= autoHitsBefore {
		t.Fatalf("expected Start() to trigger initial keep-alive ping after initialDelay")
	}
}

type fakePersistentDB struct {
	mu      sync.Mutex
	fail    bool
	dlTotal int64
	bytes   int64
	daily   int64
	recs    map[int]db.RecentFileRecord
}

func (f *fakePersistentDB) Ping(_ context.Context) error { return nil }
func (f *fakePersistentDB) RecordRecentFile(_ context.Context, rec db.RecentFileRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recs == nil {
		f.recs = make(map[int]db.RecentFileRecord)
	}
	f.recs[rec.MsgID] = rec
	return nil
}
func (f *fakePersistentDB) ListRecentFiles(_ context.Context, _ int) ([]db.RecentFileRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.RecentFileRecord
	for _, r := range f.recs {
		out = append(out, r)
	}
	return out, nil
}
func (f *fakePersistentDB) DeleteRecentFile(_ context.Context, msgID int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.recs[msgID]
	delete(f.recs, msgID)
	return ok, nil
}
func (f *fakePersistentDB) FlushUsageDeltas(_ context.Context, dlByMsg map[int]int64, bytesByMsg map[int]int64, dailyStreamed map[string]int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("transient db error")
	}
	for _, v := range dlByMsg {
		f.dlTotal += v
	}
	for _, v := range bytesByMsg {
		f.bytes += v
	}
	for _, v := range dailyStreamed {
		f.daily += v
	}
	return nil
}
func (f *fakePersistentDB) GetStatsSummary(_ context.Context) (db.FileStatsSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return db.FileStatsSummary{TotalStreamed: f.daily}, nil
}

func TestStoreBufferedDeltaFlushAndRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fdb := &fakePersistentDB{fail: true}
	st := NewStore("", nil)
	st.AttachDatabase(ctx, fdb)

	st.IncrementDownload(77)
	st.RecordBytesStreamed(77, 1048576)

	// Failed flush preserves buffered counters for retry.
	if err := st.Flush(ctx); err == nil {
		t.Fatal("expected transient flush error")
	}
	fdb.mu.Lock()
	fdb.fail = false
	fdb.mu.Unlock()

	if err := st.Flush(ctx); err != nil {
		t.Fatalf("retry Flush failed: %v", err)
	}
	fdb.mu.Lock()
	defer fdb.mu.Unlock()
	if fdb.dlTotal != 1 || fdb.bytes != 1048576 || fdb.daily != 1048576 {
		t.Fatalf("expected re-queued deltas flushed once, got dl=%d bytes=%d daily=%d", fdb.dlTotal, fdb.bytes, fdb.daily)
	}
}

func TestNodePoolParsesWorkerVersionMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","version":"2.1.0","commit":"39aac29","version_label":"v2.1.0 (39aac29)","build_time":"2026-12-09T07:10:00Z","bot_workers":10,"active_streams":2}`))
	}))
	defer srv.Close()

	np := NewNodePool(func() string { return "https://oracle.example" }, []string{srv.URL})
	np.ProbeAll(context.Background())

	statuses := np.Statuses()
	if len(statuses) != 1 {
		t.Fatalf("expected 1 worker status, got %d", len(statuses))
	}
	st := statuses[0]
	if !st.Healthy || st.Version != "2.1.0" || st.Commit != "39aac29" || st.VersionLabel != "v2.1.0 (39aac29)" || st.BuildTime != "2026-12-09T07:10:00Z" {
		t.Fatalf("unexpected parsed worker version metadata: %+v", st)
	}
}

func TestTieredNodePoolPriorityIsolationAndOverflow(t *testing.T) {
	node3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","node_role":"stream_app","bot_workers":10,"active_streams":12,"max_concurrent_streams":48}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer node3.Close()

	node1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":9,"active_streams":1}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer node1.Close()

	np := NewTieredNodePool(func() string { return "https://oracle.example" }, []string{node3.URL}, []string{node1.URL})
	np.ProbeAll(context.Background())

	// Download mirrors strictly exclude Tier-1 node3.
	dlMirrors := np.HealthyDownloadMirrors()
	if len(dlMirrors) != 1 || dlMirrors[0] != node1.URL {
		t.Fatalf("expected download mirrors to exclude Tier-1 node3, got %v", dlMirrors)
	}
	if dlTarget, ok := np.PickDownloadTarget("split", false, 0); !ok || dlTarget != node1.URL {
		t.Fatalf("expected /dl/ target node1, got %q ok=%v", dlTarget, ok)
	}

	// App stream stays pinned to Tier-1 node3 while below 85% (12 < 40).
	t1, t2 := np.AppStreamMirrorTiers(85)
	if len(t1) != 1 || t1[0] != node3.URL || len(t2) != 1 || t2[0] != node1.URL {
		t.Fatalf("unexpected AppStreamMirrorTiers below cap: t1=%v t2=%v", t1, t2)
	}
	if appTarget, ok := np.PickAppStreamTarget("split", false, 0, 85); !ok || appTarget != node3.URL {
		t.Fatalf("expected app target node3 below cap, got %q ok=%v", appTarget, ok)
	}

	// Saturate node3 to 41/48 (>= 85% soft cap of 40) -> Tier-1 drops and traffic overflows seamlessly to Tier-2 node1.
	np.mu.Lock()
	st3 := np.statuses[node3.URL]
	st3.ActiveStreams = 41
	np.statuses[node3.URL] = st3
	np.mu.Unlock()

	t1Full, t2Full := np.AppStreamMirrorTiers(85)
	if len(t1Full) != 0 || len(t2Full) != 1 || t2Full[0] != node1.URL {
		t.Fatalf("expected saturated node3 excluded from t1 and overflow to node1, got t1=%v t2=%v", t1Full, t2Full)
	}
	if overflowTarget, ok := np.PickAppStreamTarget("split", false, 0, 85); !ok || overflowTarget != node1.URL {
		t.Fatalf("expected overflow target node1 when node3 at 41/48, got %q ok=%v", overflowTarget, ok)
	}
}

func TestClusterHeartbeatTelemetryScoringAndAffinity(t *testing.T) {
	node3 := "https://node3.example"
	tier2a := "https://tier2a.example"
	tier2b := "https://tier2b.example"

	np := NewTieredNodePool(func() string { return "https://main.example" }, []string{node3}, []string{tier2a, tier2b})

	// Reject unknown nodes cleanly.
	if np.ApplyHeartbeat(HeartbeatPayload{URL: "https://rogue.example", Ready: true}) {
		t.Fatalf("expected unregistered heartbeat URL to be rejected")
	}

	// Push heartbeats for all configured nodes.
	if !np.ApplyHeartbeat(HeartbeatPayload{
		URL:                  node3,
		Ready:                true,
		Mode:                 "worker",
		NodeRole:             "stream-app",
		BotTotal:             10,
		BotReady:             10,
		MaxConcurrentStreams: 48,
	}) {
		t.Fatalf("expected node3 heartbeat accepted")
	}
	if !np.ApplyHeartbeat(HeartbeatPayload{
		URL:                  tier2a,
		Ready:                true,
		Mode:                 "worker",
		BotTotal:             5,
		BotReady:             5,
		ActiveDownloads:      0,
		EWMAChunkBPS:         40_000_000,
		EWMATTFBMS:           90,
		MaxConcurrentStreams: 24,
		RSSMB:                180,
		MemLimitMB:           512,
	}) {
		t.Fatalf("expected tier2a heartbeat accepted")
	}
	if !np.ApplyHeartbeat(HeartbeatPayload{
		URL:                  tier2b,
		Ready:                true,
		Mode:                 "worker",
		BotTotal:             5,
		BotReady:             5,
		ActiveDownloads:      10,
		EWMAChunkBPS:         10_000_000,
		EWMATTFBMS:           220,
		MaxConcurrentStreams: 24,
		RSSMB:                180,
		MemLimitMB:           512,
	}) {
		t.Fatalf("expected tier2b heartbeat accepted")
	}

	// Watch mirrors must strictly exclude node3 and rank tier2a ahead of download-busy tier2b.
	watchMirrors := np.HealthyWatchMirrors()
	if len(watchMirrors) != 2 || watchMirrors[0] != tier2a || watchMirrors[1] != tier2b {
		t.Fatalf("unexpected HealthyWatchMirrors order: %v", watchMirrors)
	}

	// Verify bot_ready == 0 drops score to 0.
	zeroBotScore := ComputeNodeScore(RemoteNodeStatus{
		Healthy: true, Ready: true, BotTotal: 5, BotReady: 0, BotCooldown: 5, MaxConcurrentStreams: 24,
	}, 0, TrafficClassWatch)
	if zeroBotScore != 0 {
		t.Fatalf("expected 0 score when all bots are in cooldown, got %v", zeroBotScore)
	}

	// Rendezvous affinity must pick consistently and stay off node3.
	firstPick, ok := np.PickAffinityTarget("split", TrafficClassWatch, "1.2.3.4|555", false, 0)
	if !ok || firstPick == node3 {
		t.Fatalf("unexpected first affinity pick: %q ok=%v", firstPick, ok)
	}
	for i := 0; i < 5; i++ {
		again, okAgain := np.PickAffinityTarget("split", TrafficClassWatch, "1.2.3.4|555", false, 0)
		if !okAgain || again != firstPick {
			t.Fatalf("expected consistent affinity pick %q, got %q (ok=%v)", firstPick, again, okAgain)
		}
	}

	// Saturate firstPick (>= 80% streams) and equalize tier2a/tier2b downloads -> affinity breaks cleanly to alternate Tier-2 node.
	alt := tier2b
	if firstPick == tier2b {
		alt = tier2a
	}
	np.ApplyHeartbeat(HeartbeatPayload{
		URL:                  firstPick,
		Ready:                true,
		Mode:                 "worker",
		BotTotal:             5,
		BotReady:             5,
		ActiveStreams:        22,
		MaxConcurrentStreams: 24,
		RSSMB:                200,
		MemLimitMB:           512,
	})
	np.ApplyHeartbeat(HeartbeatPayload{
		URL:                  alt,
		Ready:                true,
		Mode:                 "worker",
		BotTotal:             5,
		BotReady:             5,
		ActiveStreams:        1,
		MaxConcurrentStreams: 24,
		RSSMB:                180,
		MemLimitMB:           512,
	})
	failoverPick, okFail := np.PickAffinityTarget("split", TrafficClassWatch, "1.2.3.4|555", false, 0)
	if !okFail || failoverPick != alt {
		t.Fatalf("expected saturated %q to break affinity to %q, got %q ok=%v", firstPick, alt, failoverPick, okFail)
	}

	// Equalize both Tier-2 nodes and verify RecordDispatch prevents burst herding.
	for _, u := range []string{tier2a, tier2b} {
		np.ApplyHeartbeat(HeartbeatPayload{
			URL:                  u,
			Ready:                true,
			Mode:                 "worker",
			BotTotal:             5,
			BotReady:             5,
			ActiveStreams:        0,
			MaxConcurrentStreams: 24,
			RSSMB:                150,
			MemLimitMB:           512,
		})
	}
	d1, _ := np.PickDownloadTarget("redirect", false, 0)
	np.RecordDispatch(d1)
	d2, _ := np.PickDownloadTarget("redirect", false, 0)
	if d2 == d1 {
		t.Fatalf("expected RecordDispatch on %q to shift next equal-load redirect to peer, got %q again", d1, d2)
	}
}

