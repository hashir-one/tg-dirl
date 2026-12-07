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
		{ID: "bot-1", Kind: "bot", Healthy: true, CooldownSec: 12},
	}
}

func (f *fakeAdminPool) PingWorkers(_ context.Context) []tginternal.WorkerPing {
	return []tginternal.WorkerPing{
		{ID: "bot-primary", Kind: "bot", OK: true, LatencyMS: 22},
		{ID: "bot-1", Kind: "bot", OK: true, LatencyMS: 31},
	}
}

func (f *fakeAdminPool) ClearWorkerCooldown(id string) bool {
	if id == "bot-1" {
		f.cleared = id
		return true
	}
	return false
}

func TestWatchPlayerPageAndEscaping(t *testing.T) {
	payload := []byte("video-bytes")
	cfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://example.test",
		BrandName:            "TestStream",
		EnableWatchPlayer:    true,
		WorkerRoutingMode:    "split",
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

	wNode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":9,"active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer wNode.Close()

	nodes := state.NewNodePool(cfg.GetBaseURL, []string{wNode.URL})
	nodes.ProbeAll(context.Background())

	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: meta}, fs, func() bool { return true })
	srv.AttachAdmin(state.NewStore("", nil), &fakeAdminPool{}, nil, nodes)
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
	for _, want := range []string{
		`data:image/svg+xml`,
		`viewport-fit=cover`,
		`#d4af37`,
		`pill-ext">MKV<`,
		`Cluster Pool (9 worker bots`,
		`id="playerSource"`,
		`id="seekBackBtn"`,
		`id="seekFwdBtn"`,
		`id="speedBtn"`,
		`VLC Player`,
		`MX Player Pro`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in redesigned /watch output", want)
		}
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
	cdResp := doAuthed(http.MethodPost, "/admin/api/workers/bot-1/clear-cooldown", nil)
	_ = cdResp.Body.Close()
	if cdResp.StatusCode != http.StatusOK || ap.cleared != "bot-1" {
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

	// /healthz exposes total bot_workers from the attached pool.
	hzResp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var hz struct {
		Status     string `json:"status"`
		Ready      bool   `json:"ready"`
		BotWorkers int    `json:"bot_workers"`
	}
	if err := json.NewDecoder(hzResp.Body).Decode(&hz); err != nil {
		_ = hzResp.Body.Close()
		t.Fatalf("decode /healthz failed: %v", err)
	}
	_ = hzResp.Body.Close()
	if hzResp.StatusCode != http.StatusOK || !hz.Ready || hz.BotWorkers != 2 {
		t.Fatalf("unexpected /healthz payload: status=%d %+v", hzResp.StatusCode, hz)
	}
}

func TestDistributedWorkerRedirectAndLocalBypass(t *testing.T) {
	remoteTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer remoteTS.Close()

	payload := []byte("0123456789abcdef")
	cfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://main.example",
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      10,
		WorkerRoutingMode:    "redirect",
		WorkerNodes:          []string{remoteTS.URL},
	}

	nodes := state.NewNodePool(cfg.GetBaseURL, cfg.GetWorkerNodes())
	nodes.ProbeAll(context.Background())

	fileMeta := &tginternal.FileMeta{
		MsgID:    11,
		FileName: "movie-4gb.mkv",
		Size:     3500 * 1024 * 1024,
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
	}
	signer := tgcrypto.NewSigner([]byte("shared-secret"))
	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: fileMeta}, fs, func() bool { return true })
	srv.AttachAdmin(state.NewStore("", nil), &fakeAdminPool{}, nil, nodes)

	mainTS := httptest.NewServer(srv.Handler())
	defer mainTS.Close()

	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	tok, _ := signer.Sign(11, 0)
	// Any file size up to 4 GB redirects to healthy worker in redirect mode.
	resp, err := noRedirectClient.Get(mainTS.URL + "/dl/" + tok + "/movie-4gb.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 redirect to worker, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != remoteTS.URL+"/dl/"+tok+"/movie-4gb.mkv" {
		t.Fatalf("unexpected Location header: %q", loc)
	}

	// ?local=1 must bypass worker redirect and stream locally.
	localReq, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/dl/"+tok+"/movie-4gb.mkv?local=1", nil)
	localReq.Header.Set("Range", "bytes=0-4")
	localResp, err := noRedirectClient.Do(localReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = localResp.Body.Close()
	if localResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 with ?local=1 Range, got %d", localResp.StatusCode)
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
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer w1.Close()

	payload := []byte("0123456789abcdef")
	cfg := &config.Config{
		Port:                    "0",
		BaseURL:                 "https://main.example",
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

	// 1. Metalink v3 (.metalink) with WorkerIncludeSelf=false contains w1 mirror and omits ?local=1.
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
	if !strings.Contains(m3Body, w1.URL+"/dl/"+tok) || strings.Contains(m3Body, "local=1") {
		t.Fatalf("metalink v3 unexpected mirror URLs (includeSelf=false):\n%s", m3Body)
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

	// 3. split mode (WorkerIncludeSelf=false): HEAD stays 200, un-ranged GET and ranged GET redirect 307 to w1.
	headReq, _ := http.NewRequest(http.MethodHead, ts.URL+"/dl/"+tok+"/file.mkv", nil)
	hRes, _ := noRedir.Do(headReq)
	_ = hRes.Body.Close()
	if hRes.StatusCode != http.StatusOK {
		t.Fatalf("expected HEAD in split mode to return 200, got %d", hRes.StatusCode)
	}

	fullRes, _ := noRedir.Get(ts.URL + "/dl/" + tok + "/file.mkv")
	_ = fullRes.Body.Close()
	if fullRes.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(fullRes.Header.Get("Location"), w1.URL+"/dl/"+tok) {
		t.Fatalf("expected un-ranged GET in split mode (includeSelf=false) to 307 to w1, got status=%d loc=%q", fullRes.StatusCode, fullRes.Header.Get("Location"))
	}

	rReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/dl/"+tok+"/file.mkv", nil)
	rReq.Header.Set("Range", "bytes=2-6")
	rRes, _ := noRedir.Do(rReq)
	_ = rRes.Body.Close()
	if rRes.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(rRes.Header.Get("Location"), w1.URL+"/dl/"+tok) {
		t.Fatalf("expected ranged GET in split mode to 307 to w1, got status=%d loc=%q", rRes.StatusCode, rRes.Header.Get("Location"))
	}

	// With WorkerIncludeSelf=true, un-ranged GET stays 200 locally and metalink includes ?local=1.
	incTrue := true
	if _, err := cfg.ApplyRuntimePatch(config.RuntimePatch{WorkerIncludeSelf: &incTrue}); err != nil {
		t.Fatal(err)
	}
	fullSelfRes, _ := noRedir.Get(ts.URL + "/dl/" + tok + "/file.mkv")
	_ = fullSelfRes.Body.Close()
	if fullSelfRes.StatusCode != http.StatusOK {
		t.Fatalf("expected un-ranged GET with WorkerIncludeSelf=true to stay 200, got %d", fullSelfRes.StatusCode)
	}
	m3SelfResp, err := ts.Client().Get(ts.URL + "/meta/" + tok + "/fdm%20test.mkv.metalink")
	if err != nil {
		t.Fatal(err)
	}
	m3SelfRaw, _ := io.ReadAll(m3SelfResp.Body)
	_ = m3SelfResp.Body.Close()
	if !strings.Contains(string(m3SelfRaw), "https://main.example/dl/"+tok) || !strings.Contains(string(m3SelfRaw), "local=1") {
		t.Fatalf("expected metalink with WorkerIncludeSelf=true to include main ?local=1:\n%s", string(m3SelfRaw))
	}

	// Restore WorkerIncludeSelf=false before SSO & Keep-Alive tests.
	incFalse := false
	if _, err := cfg.ApplyRuntimePatch(config.RuntimePatch{WorkerIncludeSelf: &incFalse}); err != nil {
		t.Fatal(err)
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

	// 6. With WorkerIncludeSelf=false and all workers down, HEAD stays 200 while GET and Metalink return 503.
	w1.Close()
	nodes.ProbeAll(context.Background())
	headDownRes, _ := noRedir.Do(headReq)
	_ = headDownRes.Body.Close()
	if headDownRes.StatusCode != http.StatusOK {
		t.Fatalf("expected HEAD with workers down to return 200, got %d", headDownRes.StatusCode)
	}
	getDownRes, _ := noRedir.Get(ts.URL + "/dl/" + tok + "/file.mkv")
	_ = getDownRes.Body.Close()
	if getDownRes.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when includeSelf=false and all workers unavailable, got %d", getDownRes.StatusCode)
	}
	m3DownRes, _ := noRedir.Get(ts.URL + "/meta/" + tok + "/file.mkv.metalink")
	_ = m3DownRes.Body.Close()
	if m3DownRes.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 metalink when includeSelf=false and all workers unavailable, got %d", m3DownRes.StatusCode)
	}
}
