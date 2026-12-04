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

func (f *fakeAdminPool) AddLiveUserSession(_ context.Context, _ string) (*tginternal.WorkerSnapshot, error) {
	return &tginternal.WorkerSnapshot{ID: "user-2", Kind: "user", Healthy: true}, nil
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

func TestMetalinkV3V4AndSplitMode(t *testing.T) {
	w1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"service":"tg-dirl","ready":true}`))
			return
		}
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","supports_large":false,"active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer w1.Close()

	payload := []byte("0123456789abcdef")
	cfg := &config.Config{
		Port:                    "0",
		BaseURL:                 "https://main.example",
		LargeFileThreshold:      1024,
		MaxConcurrentStreams:    10,
		MaxStreamsPerIP:         10,
		WorkerRoutingMode:       "split",
		WorkerNodes:             []string{w1.URL},
		KeepAliveEnabled:        true,
		KeepAliveIncludeWorkers: true,
		KeepAliveIntervalSec:    240,
		AdminUser:               "admin",
		AdminPassword:           "pw123456",
	}

	nodes := state.NewNodePool(cfg.GetBaseURL, cfg.GetWorkerNodes())
	nodes.ProbeAll(context.Background())

	metaSmall := &tginternal.FileMeta{
		MsgID:    21,
		FileName: "fdm & test.mkv",
		Size:     int64(len(payload)),
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
	}
	signer := tgcrypto.NewSigner([]byte("metalink-secret-key"))
	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: metaSmall}, fs, func() bool { return true })
	srv.AttachAdmin(state.NewStore("", nil), &fakeAdminPool{}, nil, nodes)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	noRedir := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	tok, _ := signer.Sign(21, 0)

	// 1. Metalink v3 (.metalink) contains both w1 mirror and main ?local=1.
	m3Resp, err := ts.Client().Get(ts.URL + "/meta/" + tok + "/fdm%20test.mkv.metalink")
	if err != nil {
		t.Fatal(err)
	}
	m3Raw, _ := io.ReadAll(m3Resp.Body)
	_ = m3Resp.Body.Close()
	if m3Resp.StatusCode != http.StatusOK || !strings.Contains(m3Resp.Header.Get("Content-Type"), "application/metalink+xml") {
		t.Fatalf("unexpected metalink v3 status=%d ct=%s", m3Resp.StatusCode, m3Resp.Header.Get("Content-Type"))
	}
	m3Body := string(m3Raw)
	if !strings.Contains(m3Body, w1.URL+"/dl/"+tok) || !strings.Contains(m3Body, "https://main.example/dl/"+tok) || !strings.Contains(m3Body, "local=1") {
		t.Fatalf("metalink v3 missing expected mirror URLs:\n%s", m3Body)
	}

	// 2. Metalink v4 (.meta4).
	m4Resp, err := ts.Client().Get(ts.URL + "/meta/" + tok + "/fdm.meta4")
	if err != nil {
		t.Fatal(err)
	}
	m4Raw, _ := io.ReadAll(m4Resp.Body)
	_ = m4Resp.Body.Close()
	if m4Resp.StatusCode != http.StatusOK || !strings.Contains(string(m4Raw), "urn:ietf:params:xml:ns:metalink") {
		t.Fatalf("unexpected metalink v4 response: status=%d body=%s", m4Resp.StatusCode, string(m4Raw))
	}

	// 3. split mode: HEAD stays 200, un-ranged GET stays 200, ranged GET gets 307 to w1.
	headReq, _ := http.NewRequest(http.MethodHead, ts.URL+"/dl/"+tok+"/file.mkv", nil)
	hRes, _ := noRedir.Do(headReq)
	_ = hRes.Body.Close()
	if hRes.StatusCode != http.StatusOK {
		t.Fatalf("expected HEAD in split mode to return 200, got %d", hRes.StatusCode)
	}

	fullRes, _ := noRedir.Get(ts.URL + "/dl/" + tok + "/file.mkv")
	_ = fullRes.Body.Close()
	if fullRes.StatusCode != http.StatusOK {
		t.Fatalf("expected un-ranged GET in split mode to stay 200, got %d", fullRes.StatusCode)
	}

	rReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/dl/"+tok+"/file.mkv", nil)
	rReq.Header.Set("Range", "bytes=2-6")
	rRes, _ := noRedir.Do(rReq)
	_ = rRes.Body.Close()
	if rRes.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(rRes.Header.Get("Location"), w1.URL+"/dl/"+tok) {
		t.Fatalf("expected ranged GET in split mode to 307 to w1, got status=%d loc=%q", rRes.StatusCode, rRes.Header.Get("Location"))
	}

	// 4. Remote worker SSO must allow configured w1 URL and block arbitrary external URLs.
	loginPayload, _ := json.Marshal(map[string]string{"username": "admin", "password": "pw123456"})
	lResp, _ := ts.Client().Post(ts.URL+"/admin/api/login", "application/json", bytes.NewReader(loginPayload))
	_ = lResp.Body.Close()
	cookies := lResp.Cookies()

	ssoReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/api/remote-workers/sso?url="+w1.URL, nil)
	for _, c := range cookies {
		ssoReq.AddCookie(c)
	}
	ssoRes, _ := noRedir.Do(ssoReq)
	_ = ssoRes.Body.Close()
	if ssoRes.StatusCode != http.StatusFound || !strings.Contains(ssoRes.Header.Get("Location"), w1.URL+"/admin/sso?token=") {
		t.Fatalf("expected valid remote SSO redirect, got status=%d loc=%q", ssoRes.StatusCode, ssoRes.Header.Get("Location"))
	}

	badSSOReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/api/remote-workers/sso?url=https://evil.example", nil)
	for _, c := range cookies {
		badSSOReq.AddCookie(c)
	}
	badSSORes, _ := noRedir.Do(badSSOReq)
	_ = badSSORes.Body.Close()
	if badSSORes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unconfigured SSO target, got %d", badSSORes.StatusCode)
	}

	// 5. Built-in Keep-Alive manual sweep via /admin/api/keepalive/ping.
	ka := state.NewKeepAlivePinger(true, 240, cfg.GetKeepAliveTargets(), zap.NewNop())
	srv.AttachKeepAlive(ka)
	pingKAReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/admin/api/keepalive/ping", nil)
	for _, c := range cookies {
		pingKAReq.AddCookie(c)
	}
	pingKARes, err := ts.Client().Do(pingKAReq)
	if err != nil {
		t.Fatal(err)
	}
	pingKARaw, _ := io.ReadAll(pingKARes.Body)
	_ = pingKARes.Body.Close()
	if pingKARes.StatusCode != http.StatusOK || !strings.Contains(string(pingKARaw), `"status_code":200`) {
		t.Fatalf("expected 200 OK keepalive sweep against w1, got status=%d body=%s", pingKARes.StatusCode, string(pingKARaw))
	}
}
