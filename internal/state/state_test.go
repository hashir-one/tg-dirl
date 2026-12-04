package state

import (
	"testing"
	"time"

	"go.uber.org/zap"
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
		SupportsLarge: true,
	}
	np.statuses["https://worker-b.example"] = RemoteNodeStatus{
		URL:           "https://worker-b.example",
		Healthy:       true,
		Ready:         true,
		ActiveStreams: 1,
		SupportsLarge: false,
	}
	np.mu.Unlock()

	// Small file routes to least-loaded worker-b.
	target, ok := np.PickRedirectTarget(100, 2000, false, 0)
	if !ok || target != "https://worker-b.example" {
		t.Fatalf("expected least-loaded worker-b, got %q ok=%v", target, ok)
	}

	// Large file only routes to supports_large=true worker-a.
	targetLarge, ok := np.PickRedirectTarget(5000, 2000, false, 0)
	if !ok || targetLarge != "https://worker-a.example" {
		t.Fatalf("expected large-capable worker-a, got %q ok=%v", targetLarge, ok)
	}
}
