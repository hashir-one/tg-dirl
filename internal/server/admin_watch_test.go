package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/state"
	"tg-dirl/internal/stream"
	tginternal "tg-dirl/internal/tg"
)

type fakeAdminPool struct {
	cleared string
}

func (f *fakeAdminPool) Snapshots() []tginternal.WorkerSnapshot {
	return []tginternal.WorkerSnapshot{
		{ID: "bot-primary", Kind: "bot", Healthy: true, ActiveStreams: 1},
		{ID: "user-1", Kind: "user", Healthy: true, Premium: false, CooldownSec: 12},
	}
}

func (f *fakeAdminPool) PingWorkers(_ context.Context) []tginternal.WorkerPing {
	return []tginternal.WorkerPing{
		{ID: "bot-primary", Kind: "bot", OK: true, LatencyMS: 22},
		{ID: "user-1", Kind: "user", OK: true, LatencyMS: 31},
	}
}

func (f *fakeAdminPool) ClearWorkerCooldown(id string) bool {
	if id == "user-1" {
		f.cleared = id
		return true
	}
	return false
}

func (f *fakeAdminPool) HasUserWorkers() bool {
	return true
}

func TestWatchPlayerPageAndEscaping(t *testing.T) {
	payload := []byte("video-bytes")
	cfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://example.test",
		BrandName:            "TestStream",
		EnableWatchPlayer:    true,
		LargeFileThreshold:   config.DefaultLargeFileThresholdBytes,
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      10,
	}
	signer := tgcrypto.NewSigner([]byte("watch-secret-key"))
	meta := &tginternal.FileMeta{
		MsgID:    42,
		FileName: `movie"<script>alert(1)</script>.mkv`,
		Size:     int64(len(payload)),
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
	}

	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: meta}, fs, func() bool { return true })
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	tok, _ := signer.Sign(42, 0)
	resp, err := ts.Client().Get(ts.URL + "/watch/" + tok + "/movie.mkv")
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /watch, got %d", resp.StatusCode)
	}
	body := string(bodyBytes)
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("unescaped filename rendered into HTML/script")
	}
	if !strings.Contains(body, "https://example.test/stream/"+tok) || !strings.Contains(body, "https://example.test/dl/"+tok) {
		t.Fatalf("expected absolute stream and download links in /watch output")
	}
	// /watch must never invoke MTProto chunk streaming directly.
	if fs.calls.Load() != 0 {
		t.Fatalf("expected 0 chunk streams during /watch page load, got %d", fs.calls.Load())
	}

	// Disabling WatchPlayer must return 404 immediately.
	disabled := false
	if _, err := cfg.ApplyRuntimePatch(config.RuntimePatch{EnableWatchPlayer: &disabled}); err != nil {
		t.Fatal(err)
	}
	resp2, err := ts.Client().Get(ts.URL + "/watch/" + tok + "/movie.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when watch player disabled, got %d", resp2.StatusCode)
	}
}

func TestAdminDashboardAuthSettingsWorkersAndLogs(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("DATA_DIR", tmp)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "api-hash-demo")
	t.Setenv("BOT_TOKEN", "123:bot-token-demo")
	t.Setenv("LOG_CHANNEL", "-1001234567890")
	t.Setenv("ADMIN_USER", "admin")
	t.Setenv("ADMIN_PASSWORD", "pass-123456")
	t.Setenv("SECRET_KEY", "unit-test-secret")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}

	sink := state.NewLogSink(cfg.AtomicLogLevel)
	log := zap.New(sink)
	st := state.NewStore(cfg.DataDir, sink)
	st.RecordFile(state.RecentFile{
		MsgID:    88,
		Token:    "tok88",
		FileName: "sample.mp4",
		Size:     2048,
		MimeType: "video/mp4",
	})

	signer := tgcrypto.NewSigner(cfg.SecretKey)
	cache := stream.NewStreamer(cfg, log, nil)
	srv := NewServerWithStreamer(cfg, log, signer, fakeMetaLookup{}, &fakeRangeStreamer{}, func() bool { return true })
	ap := &fakeAdminPool{}
	srv.AttachAdmin(st, ap, cache)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated overview API must reject with 401.
	unauthResp, err := ts.Client().Get(ts.URL + "/admin/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated admin API, got %d", unauthResp.StatusCode)
	}

	// Sign in via /admin/api/login and capture cookie.
	loginBody, _ := json.Marshal(map[string]string{
		"username": "admin",
		"password": "pass-123456",
	})
	loginResp, err := ts.Client().Post(ts.URL+"/admin/api/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid login, got %d", loginResp.StatusCode)
	}
	cookies := loginResp.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie after login")
	}

	doAuthed := func(method, path string, body []byte) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Live update settings.
	patchBody := []byte(`{"stream_prefetch_chunks":7,"chunk_cache_mb":16,"maintenance_mode":true}`)
	upResp := doAuthed(http.MethodPut, "/admin/api/settings", patchBody)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("settings update failed: %d", upResp.StatusCode)
	}
	if cfg.GetStreamPrefetchChunks() != 7 || !cfg.IsMaintenanceMode() {
		t.Fatalf("live settings did not apply: prefetch=%d maint=%v", cfg.GetStreamPrefetchChunks(), cfg.IsMaintenanceMode())
	}
	_, capMB, _, _ := cache.CacheStats()
	if capMB != 16 {
		t.Fatalf("expected live cache resize to 16 MB, got %d", capMB)
	}

	// Clear worker cooldown.
	cdResp := doAuthed(http.MethodPost, "/admin/api/workers/user-1/clear-cooldown", nil)
	_ = cdResp.Body.Close()
	if cdResp.StatusCode != http.StatusOK || ap.cleared != "user-1" {
		t.Fatalf("clear cooldown failed: status=%d cleared=%q", cdResp.StatusCode, ap.cleared)
	}

	// Ping workers.
	pingResp := doAuthed(http.MethodPost, "/admin/api/workers/ping", nil)
	_ = pingResp.Body.Close()
	if pingResp.StatusCode != http.StatusOK {
		t.Fatalf("ping workers failed: %d", pingResp.StatusCode)
	}

	// Fetch logs and recent files.
	filesResp := doAuthed(http.MethodGet, "/admin/api/files", nil)
	filesRaw, _ := io.ReadAll(filesResp.Body)
	_ = filesResp.Body.Close()
	if !strings.Contains(string(filesRaw), "sample.mp4") {
		t.Fatalf("expected recent file sample.mp4, got %s", string(filesRaw))
	}

	logsResp := doAuthed(http.MethodGet, "/admin/api/logs", nil)
	_ = logsResp.Body.Close()
	if logsResp.StatusCode != http.StatusOK {
		t.Fatalf("logs fetch failed: %d", logsResp.StatusCode)
	}
}

func TestDistributedWorkerRedirectAndSupportsLarge(t *testing.T) {
	// Fake remote Koyeb worker /healthz server (bot-only: supports_large=false).
	remoteTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","supports_large":false,"active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer remoteTS.Close()

	payload := []byte("small-payload")
	cfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://main.example",
		LargeFileThreshold:   1024,
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      10,
		WorkerRoutingMode:    "redirect",
		WorkerNodes:          []string{remoteTS.URL},
	}

	nodes := state.NewNodePool(cfg.GetBaseURL, cfg.GetWorkerNodes())
	nodes.ProbeAll(context.Background())

	smallMeta := &tginternal.FileMeta{
		MsgID:    11,
		FileName: "small.mp4",
		Size:     int64(len(payload)),
		MimeType: "video/mp4",
		ModTime:  time.Now().UTC(),
	}
	signer := tgcrypto.NewSigner([]byte("shared-secret"))
	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: smallMeta}, fs, func() bool { return true })
	srv.AttachAdmin(state.NewStore("", nil), &fakeAdminPool{}, nil, nodes)

	mainTS := httptest.NewServer(srv.Handler())
	defer mainTS.Close()

	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	tokSmall, _ := signer.Sign(11, 0)
	// <= LargeFileThreshold must 307 redirect to remoteTS.
	resp, err := noRedirectClient.Get(mainTS.URL + "/dl/" + tokSmall + "/small.mp4")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 redirect to worker, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != remoteTS.URL+"/dl/"+tokSmall+"/small.mp4" {
		t.Fatalf("unexpected Location header: %q", loc)
	}

	// ?local=1 must bypass worker redirect and stream locally.
	localResp, err := noRedirectClient.Get(mainTS.URL + "/dl/" + tokSmall + "/small.mp4?local=1")
	if err != nil {
		t.Fatal(err)
	}
	_ = localResp.Body.Close()
	if localResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with ?local=1, got %d", localResp.StatusCode)
	}

	// > LargeFileThreshold must NOT redirect to a supports_large=false worker; stays local.
	largeMeta := &tginternal.FileMeta{
		MsgID:    12,
		FileName: "huge.mkv",
		Size:     4096, // > threshold 1024
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
	}
	srvLarge := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: largeMeta}, fs, func() bool { return true })
	srvLarge.AttachAdmin(state.NewStore("", nil), &fakeAdminPool{}, nil, nodes)
	largeTS := httptest.NewServer(srvLarge.Handler())
	defer largeTS.Close()

	tokLarge, _ := signer.Sign(12, 0)
	headReq, _ := http.NewRequest(http.MethodHead, largeTS.URL+"/dl/"+tokLarge+"/huge.mkv", nil)
	headResp, err := noRedirectClient.Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("expected large file HEAD to stay local (200), got %d", headResp.StatusCode)
	}

	rangeReq, _ := http.NewRequest(http.MethodGet, largeTS.URL+"/dl/"+tokLarge+"/huge.mkv", nil)
	rangeReq.Header.Set("Range", "bytes=0-4")
	rangeResp, err := noRedirectClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected large file Range to stream locally (206), got %d", rangeResp.StatusCode)
	}
}
