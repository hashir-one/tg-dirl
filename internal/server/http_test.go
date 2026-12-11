package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/state"
	tginternal "tg-dirl/internal/tg"
)

type countingMetaLookup struct {
	meta  *tginternal.FileMeta
	calls atomic.Int32
}

func (c *countingMetaLookup) Get(_ context.Context, msgID int) (*tginternal.FileMeta, error) {
	c.calls.Add(1)
	if c.meta != nil && c.meta.MsgID == msgID {
		return c.meta, nil
	}
	return nil, tginternal.ErrMessageNotFound
}

type fakeMetaLookup struct {
	meta *tginternal.FileMeta
}

func (f fakeMetaLookup) Get(_ context.Context, msgID int) (*tginternal.FileMeta, error) {
	if f.meta != nil && f.meta.MsgID == msgID {
		return f.meta, nil
	}
	return nil, tginternal.ErrMessageNotFound
}

type fakeRangeStreamer struct {
	payload []byte
	calls   atomic.Int32
	holdCh  chan struct{}
}

func (f *fakeRangeStreamer) StreamRange(ctx context.Context, w http.ResponseWriter, _ *tginternal.FileMeta, start, end int64) (int64, error) {
	f.calls.Add(1)
	if f.holdCh != nil {
		select {
		case <-f.holdCh:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	n, err := w.Write(f.payload[start : end+1])
	return int64(n), err
}

func TestIDMMultiConnectionDownloadAndHeaders(t *testing.T) {
	payload := make([]byte, 8*1024*1024+777) // ~8 MiB + odd bytes
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}
	wantSum := sha256.Sum256(payload)

	cfg := &config.Config{
		Port:                 "0",
		MaxConcurrentStreams: 32,
		MaxStreamsPerIP:      16,
	}
	signer := tgcrypto.NewSigner([]byte("test-secret-key"))
	meta := &tginternal.FileMeta{
		MsgID:    55,
		FileName: "Ubuntu ISO (2026).iso",
		Size:     int64(len(payload)),
		MimeType: "application/x-iso9660-image",
		ModTime:  time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		ETag:     fmt.Sprintf(`"tg-55-%d"`, len(payload)),
	}
	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: meta}, fs, func() bool { return true })

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	tok, err := signer.Sign(55, 0)
	if err != nil {
		t.Fatal(err)
	}
	dlURL := fmt.Sprintf("%s/dl/%s/Ubuntu%%20ISO%%20(2026).iso", ts.URL, tok)

	// 1. HEAD request must return exact metadata headers and trigger zero StreamRange calls.
	headReq, _ := http.NewRequest(http.MethodHead, dlURL, nil)
	headResp, err := ts.Client().Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status=%d, want 200", headResp.StatusCode)
	}
	if headResp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("missing Accept-Ranges: bytes")
	}
	if headResp.ContentLength != int64(len(payload)) {
		t.Fatalf("HEAD Content-Length=%d, want %d", headResp.ContentLength, len(payload))
	}
	if fs.calls.Load() != 0 {
		t.Fatalf("HEAD should not invoke StreamRange, got %d calls", fs.calls.Load())
	}

	// 2. Simulate IDM splitting file across 8 concurrent Range connections.
	const parts = 8
	reassembled := make([]byte, len(payload))
	partSize := int64(len(payload)) / parts
	var wg sync.WaitGroup
	errs := make(chan error, parts)

	for i := 0; i < parts; i++ {
		start := int64(i) * partSize
		end := start + partSize - 1
		if i == parts-1 {
			end = int64(len(payload)) - 1
		}
		wg.Add(1)
		go func(s, e int64) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, dlURL, nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", s, e))
			req.Header.Set("If-Range", meta.ETag)
			resp, err := ts.Client().Do(req)
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusPartialContent {
				errs <- fmt.Errorf("expected 206, got %d", resp.StatusCode)
				return
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				errs <- err
				return
			}
			if int64(len(body)) != (e-s)+1 {
				errs <- fmt.Errorf("short read for [%d-%d]: got %d", s, e, len(body))
				return
			}
			copy(reassembled[s:e+1], body)
		}(start, end)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatal(err)
	}

	gotSum := sha256.Sum256(reassembled)
	if gotSum != wantSum {
		t.Fatal("reassembled multi-connection IDM payload SHA-256 mismatch")
	}
}

func TestPerIPRateCapAndStatusCodes(t *testing.T) {
	payload := []byte("hello-world-payload")
	cfg := &config.Config{
		Port:                 "0",
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      1,
	}
	signer := tgcrypto.NewSigner([]byte("key"))
	meta := &tginternal.FileMeta{
		MsgID:    7,
		FileName: "small.txt",
		Size:     int64(len(payload)),
		MimeType: "text/plain",
		ModTime:  time.Now().UTC(),
		ETag:     `"tg-7-19"`,
	}

	hold := make(chan struct{})
	fs := &fakeRangeStreamer{payload: payload, holdCh: hold}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: meta}, fs, func() bool { return false })

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Healthcheck must return 503 when not ready.
	hResp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = hResp.Body.Close()
	if hResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when starting, got %d", hResp.StatusCode)
	}

	// Bad token -> 403.
	badResp, err := ts.Client().Get(ts.URL + "/dl/invalid-token")
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad token, got %d", badResp.StatusCode)
	}

	// Start 1 active stream, verify 2nd concurrent stream from same IP gets 429.
	tok, _ := signer.Sign(7, 0)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/dl/"+tok, nil)
		req.Header.Set("X-Forwarded-For", "1.2.3.4")
		resp, err := ts.Client().Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	// Wait briefly until first stream enters StreamRange.
	deadline := time.Now().Add(2 * time.Second)
	for fs.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/dl/"+tok, nil)
	req2.Header.Set("X-Forwarded-For", "1.2.3.4")
	resp2, err := ts.Client().Do(req2)
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when exceeding MAX_STREAMS_PER_IP, got %d", resp2.StatusCode)
	}

	close(hold)
	wg.Wait()
}

func TestStreamFastProbeStaysLocalAndBulkRedirectSkipsMetaRPC(t *testing.T) {
	payload := make([]byte, 2*1024*1024)
	for i := range payload {
		payload[i] = byte((i + 3) % 251)
	}

	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":5,"active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer workerSrv.Close()

	cfg := &config.Config{
		Port:                 "0",
		MaxConcurrentStreams: 32,
		MaxStreamsPerIP:      16,
		WorkerNodes:          []string{workerSrv.URL},
		WorkerRoutingMode:    "split",
		WorkerIncludeSelf:    false,
	}
	signer := tgcrypto.NewSigner([]byte("test-fast-probe-key"))
	meta := &tginternal.FileMeta{
		MsgID:    99,
		FileName: "movie.mkv",
		Size:     int64(len(payload)),
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
		ETag:     `"tg-99"`,
	}
	cm := &countingMetaLookup{meta: meta}
	fs := &fakeRangeStreamer{payload: payload}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, cm, fs, func() bool { return true })
	nodes := state.NewNodePool(func() string { return "https://oracle.example" }, cfg.WorkerNodes)
	nodes.ProbeAll(context.Background())
	srv.AttachAdmin(nil, nil, nil, nodes)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	noRedir := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	tok, _ := signer.Sign(99, 0)

	// 1. Bulk chunk GET > 512 KiB on /stream/ must redirect 307 WITHOUT calling MetaLookup.
	bulkReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/stream/"+tok+"/movie.mkv", nil)
	bulkReq.Header.Set("Range", "bytes=0-1048575")
	bulkResp, err := noRedir.Do(bulkReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bulkResp.Body.Close()
	if bulkResp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 redirect for 1 MiB chunk, got %d", bulkResp.StatusCode)
	}
	if cm.calls.Load() != 0 {
		t.Fatalf("expected 0 MetaLookup calls on pre-redirect, got %d", cm.calls.Load())
	}

	// 2. Small inline probe (<= 512 KiB) on /stream/ stays 206 local on origin for sub-second startup.
	probeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/stream/"+tok+"/movie.mkv", nil)
	probeReq.Header.Set("Range", "bytes=0-65535")
	probeResp, err := noRedir.Do(probeReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(probeResp.Body)
	_ = probeResp.Body.Close()
	if probeResp.StatusCode != http.StatusPartialContent || len(body) != 65536 {
		t.Fatalf("expected 206 local 65536 bytes, got status=%d len=%d", probeResp.StatusCode, len(body))
	}
	if cm.calls.Load() != 1 || fs.calls.Load() != 1 {
		t.Fatalf("expected 1 meta + 1 local stream call, got meta=%d stream=%d", cm.calls.Load(), fs.calls.Load())
	}
}

func TestHealthAndWorkerHTMLIncludeVersion(t *testing.T) {
	cfg := &config.Config{
		Port:                 "0",
		BotMode:              "worker",
		BrandName:            "AuroraTest",
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      5,
	}
	signer := tgcrypto.NewSigner([]byte("ver-key"))
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{}, &fakeRangeStreamer{}, func() bool { return true })
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", resp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	ver, _ := payload["version"].(string)
	lbl, _ := payload["version_label"].(string)
	if strings.TrimSpace(ver) == "" || strings.TrimSpace(lbl) == "" {
		t.Fatalf("expected non-empty version and version_label on /healthz, got %+v", payload)
	}
	if hdr := resp.Header.Get("X-Aurora-Version"); hdr == "" {
		t.Fatalf("expected X-Aurora-Version response header")
	}

	htmlReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/", nil)
	htmlReq.Header.Set("Accept", "text/html")
	htmlResp, err := ts.Client().Do(htmlReq)
	if err != nil {
		t.Fatal(err)
	}
	defer htmlResp.Body.Close()
	rawHTML, _ := io.ReadAll(htmlResp.Body)
	if !strings.Contains(string(rawHTML), "Build "+lbl) {
		t.Fatalf("expected worker landing HTML to contain %q, got %s", "Build "+lbl, string(rawHTML))
	}
}

func TestStreamAppOnlyEnforcementAndTieredIsolation(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 2*1024*1024)
	signer := tgcrypto.NewSigner([]byte("tiered-isolation-secret"))
	tok, _ := signer.Sign(501, 0)
	meta := &tginternal.FileMeta{
		MsgID:    501,
		FileName: "aurora_feature.mkv",
		Size:     int64(len(payload)),
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
		ETag:     `"tg-501"`,
	}

	// 1. Node 3 (STREAM_APP_ONLY=true): enforces /dl/ 403, /meta/ 403, browser /stream/ 403, allows AuroraPlay/ UA.
	node3Cfg := &config.Config{
		Port:                 "0",
		BotMode:              "worker",
		StreamAppOnly:        true,
		MaxConcurrentStreams: 48,
		MaxStreamsPerIP:      16,
	}
	node3Srv := NewServerWithStreamer(node3Cfg, zap.NewNop(), signer, &countingMetaLookup{meta: meta}, &fakeRangeStreamer{payload: payload}, func() bool { return true })
	node3TS := httptest.NewServer(node3Srv.Handler())
	defer node3TS.Close()

	// Node 3 healthz reports max_concurrent_streams and node_role=stream_app.
	hzResp, err := node3TS.Client().Get(node3TS.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var hzPayload map[string]any
	_ = json.NewDecoder(hzResp.Body).Decode(&hzPayload)
	_ = hzResp.Body.Close()
	if hzPayload["node_role"] != "stream_app" || int(hzPayload["max_concurrent_streams"].(float64)) != 48 {
		t.Fatalf("unexpected Node 3 healthz payload: %+v", hzPayload)
	}

	dlRejectResp, err := node3TS.Client().Get(node3TS.URL + "/dl/" + tok + "/aurora_feature.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = dlRejectResp.Body.Close()
	if dlRejectResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on Node 3 /dl/, got %d", dlRejectResp.StatusCode)
	}

	metaRejectResp, err := node3TS.Client().Get(node3TS.URL + "/meta/" + tok + "/aurora_feature.mkv.metalink")
	if err != nil {
		t.Fatal(err)
	}
	_ = metaRejectResp.Body.Close()
	if metaRejectResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on Node 3 /meta/, got %d", metaRejectResp.StatusCode)
	}

	browserReq, _ := http.NewRequest(http.MethodGet, node3TS.URL+"/stream/"+tok+"/aurora_feature.mkv", nil)
	browserReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0.0.0 Safari/537.36")
	browserReq.Header.Set("Range", "bytes=0-1023")
	browserResp, err := node3TS.Client().Do(browserReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = browserResp.Body.Close()
	if browserResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-app UA on Node 3 /stream/, got %d", browserResp.StatusCode)
	}

	appReq, _ := http.NewRequest(http.MethodGet, node3TS.URL+"/stream/"+tok+"/aurora_feature.mkv", nil)
	appReq.Header.Set("User-Agent", "Mozilla/5.0 AuroraPlay/1.1.0 Mobile Safari/537.36")
	appReq.Header.Set("Range", "bytes=0-65535")
	appResp, err := node3TS.Client().Do(appReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = appResp.Body.Close()
	if appResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 for AuroraPlay UA on Node 3 /stream/, got %d", appResp.StatusCode)
	}

	// 2. Main Server Tier-1 / Tier-2 Routing Isolation.
	tier2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":9,"active_streams":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer tier2Srv.Close()

	mainCfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://oracle.example",
		MaxConcurrentStreams: 32,
		MaxStreamsPerIP:      16,
		StreamWorkerNodes:    []string{node3TS.URL},
		StreamOverflowPct:    85,
		WorkerNodes:          []string{tier2Srv.URL},
		WorkerRoutingMode:    "split",
	}
	nodes := state.NewTieredNodePool(mainCfg.GetBaseURL, mainCfg.GetStreamWorkerNodes(), mainCfg.GetWorkerNodes())
	nodes.ProbeAll(context.Background())

	mainSrv := NewServerWithStreamer(mainCfg, zap.NewNop(), signer, &countingMetaLookup{meta: meta}, &fakeRangeStreamer{payload: payload}, func() bool { return true })
	mainSrv.AttachAdmin(nil, nil, nil, nodes)
	mainTS := httptest.NewServer(mainSrv.Handler())
	defer mainTS.Close()

	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// /dl/ even with AuroraPlay UA must ONLY go to Tier-2 (never Node 3).
	dlAppReq, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/dl/"+tok+"/aurora_feature.mkv", nil)
	dlAppReq.Header.Set("User-Agent", "AuroraPlay/1.1.0")
	dlAppResp, err := noRedir.Do(dlAppReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = dlAppResp.Body.Close()
	if dlAppResp.StatusCode != http.StatusTemporaryRedirect || dlAppResp.Header.Get("Location") != tier2Srv.URL+"/dl/"+tok+"/aurora_feature.mkv" {
		t.Fatalf("expected /dl/ redirected strictly to Tier-2, got status=%d loc=%q", dlAppResp.StatusCode, dlAppResp.Header.Get("Location"))
	}
	if dlAppResp.Header.Get("X-Aurora-Tier1-Mirrors") != "" {
		t.Fatalf("did not expect Tier-1 header on /dl/: %q", dlAppResp.Header.Get("X-Aurora-Tier1-Mirrors"))
	}

	// Web /watch /stream/ (without AuroraPlay/ UA) must also stay strictly on Tier-2.
	webBulkReq, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/aurora_feature.mkv", nil)
	webBulkReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0.0.0 Safari/537.36")
	webBulkReq.Header.Set("Range", "bytes=0-1048575")
	webBulkResp, err := noRedir.Do(webBulkReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = webBulkResp.Body.Close()
	if webBulkResp.Header.Get("Location") != tier2Srv.URL+"/stream/"+tok+"/aurora_feature.mkv" {
		t.Fatalf("expected Web /watch stream strictly on Tier-2, got %q", webBulkResp.Header.Get("Location"))
	}

	// AuroraPlay/ fast <= 512 KiB startup probe runs locally on Main and returns Tier-1 + Overflow headers.
	appProbeReq, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/aurora_feature.mkv", nil)
	appProbeReq.Header.Set("User-Agent", "Mozilla/5.0 AuroraPlay/1.1.0 Safari/537.36")
	appProbeReq.Header.Set("Range", "bytes=0-65535")
	appProbeResp, err := noRedir.Do(appProbeReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = appProbeResp.Body.Close()
	if appProbeResp.StatusCode != http.StatusPartialContent ||
		appProbeResp.Header.Get("X-Aurora-Tier1-Mirrors") != node3TS.URL ||
		appProbeResp.Header.Get("X-Aurora-Overflow-Mirrors") != tier2Srv.URL {
		t.Fatalf("unexpected AuroraPlay probe response: status=%d t1=%q t2=%q",
			appProbeResp.StatusCode, appProbeResp.Header.Get("X-Aurora-Tier1-Mirrors"), appProbeResp.Header.Get("X-Aurora-Overflow-Mirrors"))
	}

	// AuroraPlay/ bulk > 512 KiB stream goes strictly to Tier-1 Node 3 while under cap.
	appBulkReq, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/aurora_feature.mkv", nil)
	appBulkReq.Header.Set("User-Agent", "AuroraPlay/1.1.0")
	appBulkReq.Header.Set("Range", "bytes=0-1048575")
	appBulkResp, err := noRedir.Do(appBulkReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = appBulkResp.Body.Close()
	if appBulkResp.Header.Get("Location") != node3TS.URL+"/stream/"+tok+"/aurora_feature.mkv" {
		t.Fatalf("expected AuroraPlay bulk stream on Tier-1 Node 3, got %q", appBulkResp.Header.Get("Location"))
	}
}

func TestClusterHeartbeatEndpointAndVLCAffinityRouting(t *testing.T) {
	signer := tgcrypto.NewSigner([]byte("cluster-hb-affinity-secret"))
	dummyHealth := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":5,"active_streams":0,"max_concurrent_streams":24}`))
				return
			}
			http.NotFound(w, r)
		}))
	}
	node3TS := dummyHealth()
	defer node3TS.Close()
	t2aTS := dummyHealth()
	defer t2aTS.Close()
	t2bTS := dummyHealth()
	defer t2bTS.Close()

	cfg := &config.Config{
		Port:                 "0",
		BaseURL:              "https://main.example",
		MaxConcurrentStreams: 32,
		MaxStreamsPerIP:      16,
		StreamWorkerNodes:    []string{node3TS.URL},
		WorkerNodes:          []string{t2aTS.URL, t2bTS.URL},
		WorkerRoutingMode:    "split",
		WorkerIncludeSelf:    false,
	}
	nodes := state.NewTieredNodePool(cfg.GetBaseURL, cfg.StreamWorkerNodes, cfg.WorkerNodes)
	nodes.ProbeAll(context.Background())

	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{}, &fakeRangeStreamer{}, func() bool { return true })
	srv.AttachAdmin(nil, &fakeAdminPool{}, nil, nodes)

	mainTS := httptest.NewServer(srv.Handler())
	defer mainTS.Close()

	// 1. /healthz exposes extended telemetry fields cleanly.
	hzResp, err := mainTS.Client().Get(mainTS.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var hzBody map[string]any
	_ = json.NewDecoder(hzResp.Body).Decode(&hzBody)
	_ = hzResp.Body.Close()
	for _, k := range []string{"bot_total", "bot_ready", "active_inline", "active_downloads", "rss_mb", "mem_limit_mb"} {
		if _, exists := hzBody[k]; !exists {
			t.Fatalf("expected extended telemetry key %q on /healthz, got %+v", k, hzBody)
		}
	}

	postHB := func(hb state.HeartbeatPayload, badSig bool) (*http.Response, map[string]any) {
		raw, _ := json.Marshal(hb)
		ts := time.Now().Unix()
		sig := signer.SignClusterPayload(ts, raw)
		if badSig {
			sig = "deadbeef"
		}
		req, _ := http.NewRequest(http.MethodPost, mainTS.URL+"/internal/cluster/heartbeat", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Aurora-TS", strconv.FormatInt(ts, 10))
		req.Header.Set("X-Aurora-Sig", sig)
		res, rErr := mainTS.Client().Do(req)
		if rErr != nil {
			t.Fatal(rErr)
		}
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		_ = res.Body.Close()
		return res, out
	}

	// 2. Reject invalid HMAC signature (403) and unregistered node (accepted=false).
	badRes, _ := postHB(state.HeartbeatPayload{URL: t2aTS.URL, Ready: true}, true)
	if badRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on bad HMAC signature heartbeat, got %d", badRes.StatusCode)
	}
	unregRes, unregOut := postHB(state.HeartbeatPayload{URL: "https://unregistered.example", Ready: true}, false)
	if unregRes.StatusCode != http.StatusOK || unregOut["accepted"] != false {
		t.Fatalf("expected accepted=false for unregistered URL, got status=%d body=%+v", unregRes.StatusCode, unregOut)
	}

	// 3. Push valid heartbeats for Tier-2a & Tier-2b -> both transition to sync_source="push".
	for _, u := range []string{t2aTS.URL, t2bTS.URL} {
		okRes, okOut := postHB(state.HeartbeatPayload{
			URL:                  u,
			Ready:                true,
			Mode:                 "worker",
			BotTotal:             5,
			BotReady:             5,
			EWMAChunkBPS:         30_000_000,
			EWMATTFBMS:           100,
			MaxConcurrentStreams: 24,
			RSSMB:                150,
			MemLimitMB:           512,
		}, false)
		if okRes.StatusCode != http.StatusOK || okOut["accepted"] != true {
			t.Fatalf("expected accepted=true for %s, got status=%d out=%+v", u, okRes.StatusCode, okOut)
		}
	}

	// 4. Open-ended VLC requests (bytes=0- and seek bytes=1048576-) share affinity on same Tier-2 node and stay off Node 3.
	noRedir := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	tok, _ := signer.Sign(515, 0)
	req1, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/vlc_film.mkv", nil)
	req1.Header.Set("User-Agent", "VLC/3.0.20 LibVLC/3.0.20")
	req1.Header.Set("Range", "bytes=0-")
	r1, err := noRedir.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	_ = r1.Body.Close()
	loc1 := r1.Header.Get("Location")
	if r1.StatusCode != http.StatusTemporaryRedirect || strings.HasPrefix(loc1, node3TS.URL) {
		t.Fatalf("expected Tier-2 redirect off Node 3, got status=%d loc=%q", r1.StatusCode, loc1)
	}

	req2, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/vlc_film.mkv", nil)
	req2.Header.Set("User-Agent", "VLC/3.0.20 LibVLC/3.0.20")
	req2.Header.Set("Range", "bytes=1048576-")
	r2, err := noRedir.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = r2.Body.Close()
	loc2 := r2.Header.Get("Location")
	if loc2 != loc1 {
		t.Fatalf("expected VLC seek open-ended range affinity to keep %q, got %q", loc1, loc2)
	}

	// 5. Push saturation update on winning Tier-2 node -> next VLC seek fails over to peer Tier-2 node.
	saturatedURL := t2aTS.URL
	peerPrefix := t2bTS.URL
	if strings.HasPrefix(loc1, t2bTS.URL) {
		saturatedURL = t2bTS.URL
		peerPrefix = t2aTS.URL
	}
	postHB(state.HeartbeatPayload{
		URL:                  saturatedURL,
		Ready:                true,
		Mode:                 "worker",
		BotTotal:             5,
		BotReady:             5,
		ActiveStreams:        23,
		MaxConcurrentStreams: 24,
		RSSMB:                460,
		MemLimitMB:           512,
	}, false)

	req3, _ := http.NewRequest(http.MethodGet, mainTS.URL+"/stream/"+tok+"/vlc_film.mkv", nil)
	req3.Header.Set("User-Agent", "VLC/3.0.20 LibVLC/3.0.20")
	req3.Header.Set("Range", "bytes=2097152-")
	r3, err := noRedir.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	_ = r3.Body.Close()
	loc3 := r3.Header.Get("Location")
	if !strings.HasPrefix(loc3, peerPrefix) {
		t.Fatalf("expected saturated %q to break affinity to peer %q, got %q", saturatedURL, peerPrefix, loc3)
	}
}

func TestGzipCompressionAndPageSpeedHeaders(t *testing.T) {
	payload := bytes.Repeat([]byte("M"), 2048)
	cfg := &config.Config{
		Port:                 "0",
		BrandName:            "AuroraPlay",
		MaxConcurrentStreams: 10,
		MaxStreamsPerIP:      10,
	}
	signer := tgcrypto.NewSigner([]byte("gzip-pagespeed-secret"))
	meta := &tginternal.FileMeta{
		MsgID:    88,
		FileName: "sample.mkv",
		Size:     int64(len(payload)),
		MimeType: "video/x-matroska",
		ModTime:  time.Now().UTC(),
	}
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{meta: meta}, &fakeRangeStreamer{payload: payload}, func() bool { return true })
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Disable stdlib auto-decompression so we verify exact wire Content-Encoding header & compressed bytes.
	rawClient := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
	}

	// 1. GET / home.html compresses cleanly with gzip and sets PageSpeed / bfcache headers.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", res.StatusCode)
	}
	if ce := res.Header.Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip on home.html, got %q", ce)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("expected bfcache-friendly Cache-Control: no-cache, got %q", cc)
	}
	gzr, err := gzip.NewReader(bytes.NewReader(rawBody))
	if err != nil {
		t.Fatalf("gzip reader failed: %v", err)
	}
	plainHTML, err := io.ReadAll(gzr)
	_ = gzr.Close()
	if err != nil {
		t.Fatalf("decompress failed: %v", err)
	}
	htmlStr := string(plainHTML)
	for _, want := range []string{
		`<meta name="description"`,
		`<link rel="preconnect" href="https://image.tmdb.org" crossorigin>`,
		`AuroraPlay`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Fatalf("expected %q in decompressed home.html", want)
		}
	}

	// 2. GET /api/public/updates returns compressed JSON.
	uReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/public/updates", nil)
	uReq.Header.Set("Accept-Encoding", "gzip")
	uRes, err := rawClient.Do(uReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = uRes.Body.Close()
	if uRes.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip on /api/public/updates, got %q", uRes.Header.Get("Content-Encoding"))
	}

	// 3. GET /robots.txt returns 200 OK Allow: /.
	rRes, err := rawClient.Get(ts.URL + "/robots.txt")
	if err != nil {
		t.Fatal(err)
	}
	rBody, _ := io.ReadAll(rRes.Body)
	_ = rRes.Body.Close()
	if rRes.StatusCode != http.StatusOK || !strings.Contains(string(rBody), "Allow: /") {
		t.Fatalf("unexpected /robots.txt response: status=%d body=%q", rRes.StatusCode, string(rBody))
	}

	// 4. Streaming media /dl/ must NEVER be gzip-compressed.
	tok, _ := signer.Sign(88, 0)
	dlReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/dl/"+tok+"/sample.mkv", nil)
	dlReq.Header.Set("Accept-Encoding", "gzip")
	dlRes, err := rawClient.Do(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	dlBody, _ := io.ReadAll(dlRes.Body)
	_ = dlRes.Body.Close()
	if dlRes.Header.Get("Content-Encoding") != "" || !bytes.Equal(dlBody, payload) {
		t.Fatalf("expected raw uncompressed media download, got ce=%q len=%d", dlRes.Header.Get("Content-Encoding"), len(dlBody))
	}
}

