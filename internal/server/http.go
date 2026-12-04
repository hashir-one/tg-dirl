package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/bot"
	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/state"
	"tg-dirl/internal/stream"
	tginternal "tg-dirl/internal/tg"
)

// MetaLookup resolves FileMeta by LOG_CHANNEL message ID.
type MetaLookup interface {
	Get(ctx context.Context, msgID int) (*tginternal.FileMeta, error)
}

// RangeStreamer streams [start, end] bytes of a Telegram file to an io.Writer.
type RangeStreamer interface {
	StreamRange(ctx context.Context, w http.ResponseWriter, meta *tginternal.FileMeta, start, end int64) (int64, error)
}

type streamerAdapter struct {
	s *stream.Streamer
}

func (a streamerAdapter) StreamRange(ctx context.Context, w http.ResponseWriter, meta *tginternal.FileMeta, start, end int64) (int64, error) {
	return a.s.StreamRange(ctx, w, meta, start, end)
}

// Server serves health endpoints and high-speed RFC 9110 Range download/stream endpoints.
type Server struct {
	cfg        *config.Config
	log        *zap.Logger
	signer     *tgcrypto.Signer
	metaLookup MetaLookup
	streamer   RangeStreamer
	readyFn    func() bool

	state     *state.Store
	adminPool AdminPool
	cacheCtrl CacheController
	nodes     *state.NodePool
	keepAlive *state.KeepAlivePinger
	loginLim  *loginLimiter
	webLogin  *tginternal.WebLoginManager
	webLoginOnce sync.Once

	httpServer *http.Server
	startedAt  time.Time

	activeStreams atomic.Int64
	bytesServed   atomic.Int64
	totalRequests atomic.Int64

	ipMu      sync.Mutex
	ipStreams map[string]int
}

// NewServer constructs an HTTP server ready for ListenAndServe.
func NewServer(
	cfg *config.Config,
	log *zap.Logger,
	signer *tgcrypto.Signer,
	metaLookup MetaLookup,
	streamer *stream.Streamer,
	readyFn func() bool,
) *Server {
	return NewServerWithStreamer(cfg, log, signer, metaLookup, streamerAdapter{s: streamer}, readyFn)
}

// NewServerWithStreamer constructs a Server using a custom RangeStreamer (useful for tests).
func NewServerWithStreamer(
	cfg *config.Config,
	log *zap.Logger,
	signer *tgcrypto.Signer,
	metaLookup MetaLookup,
	streamer RangeStreamer,
	readyFn func() bool,
) *Server {
	s := &Server{
		cfg:        cfg,
		log:        log.Named("http"),
		signer:     signer,
		metaLookup: metaLookup,
		streamer:   streamer,
		readyFn:    readyFn,
		loginLim:   newLoginLimiter(),
		startedAt:  time.Now(),
		ipStreams:  make(map[string]int),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleRoot)
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /dl/{token}", s.handleDownload("attachment"))
	mux.HandleFunc("GET /dl/{token}/{filename}", s.handleDownload("attachment"))
	mux.HandleFunc("GET /stream/{token}", s.handleDownload("inline"))
	mux.HandleFunc("GET /stream/{token}/{filename}", s.handleDownload("inline"))
	mux.HandleFunc("GET /watch/{token}", s.handleWatch)
	mux.HandleFunc("GET /watch/{token}/{filename}", s.handleWatch)
	mux.HandleFunc("GET /meta/{token}", s.handleMetalink)
	mux.HandleFunc("GET /meta/{token}/{filename}", s.handleMetalink)
	mux.HandleFunc("GET /admin", s.handleAdminPage)
	mux.HandleFunc("GET /admin/sso", s.handleAdminSSO)
	mux.HandleFunc("POST /admin/api/login", s.handleAdminLogin)
	mux.HandleFunc("POST /admin/api/logout", s.handleAdminLogout)
	mux.HandleFunc("GET /admin/api/overview", s.requireAdmin(s.handleAdminOverview))
	mux.HandleFunc("GET /admin/api/settings", s.requireAdmin(s.handleAdminGetSettings))
	mux.HandleFunc("PUT /admin/api/settings", s.requireAdmin(s.handleAdminUpdateSettings))
	mux.HandleFunc("POST /admin/api/settings/reset", s.requireAdmin(s.handleAdminResetSettings))
	mux.HandleFunc("POST /admin/api/workers/ping", s.requireAdmin(s.handleAdminPingWorkers))
	mux.HandleFunc("POST /admin/api/workers/{id}/clear-cooldown", s.requireAdmin(s.handleAdminClearCooldown))
	mux.HandleFunc("POST /admin/api/remote-workers/probe", s.requireAdmin(s.handleAdminProbeRemoteWorkers))
	mux.HandleFunc("POST /admin/api/keepalive/ping", s.requireAdmin(s.handleAdminPingKeepAlive))
	mux.HandleFunc("GET /admin/api/remote-workers/sso", s.requireAdmin(s.handleAdminRemoteWorkerSSO))
	mux.HandleFunc("POST /admin/api/session-login/start", s.requireAdmin(s.handleAdminSessionLoginStart))
	mux.HandleFunc("POST /admin/api/session-login/verify", s.requireAdmin(s.handleAdminSessionLoginVerify))
	mux.HandleFunc("GET /admin/api/files", s.requireAdmin(s.handleAdminListFiles))
	mux.HandleFunc("DELETE /admin/api/files/{msgID}", s.requireAdmin(s.handleAdminDeleteFile))
	mux.HandleFunc("GET /admin/api/logs", s.requireAdmin(s.handleAdminLogs))

	s.httpServer = &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
		WriteTimeout:      0, // Disabled so multi-hour 4 GB IDM/FDM downloads are never terminated.
		IdleTimeout:       120 * time.Second,
	}
	return s
}

// Handler returns the underlying HTTP handler (useful for httptest.Server).
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// ListenAndServe starts the HTTP server.
func (s *Server) ListenAndServe() error {
	s.log.Info("HTTP streaming server listening",
		zap.String("addr", s.httpServer.Addr),
		zap.String("base_url", s.cfg.GetBaseURL()),
	)
	return s.httpServer.ListenAndServe()
}

// Shutdown gracefully drains active HTTP requests.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

// Stats returns live HTTP server telemetry.
func (s *Server) Stats() bot.ServerStats {
	return bot.ServerStats{
		ActiveStreams: s.activeStreams.Load(),
		BytesServed:   s.bytesServed.Load(),
		TotalRequests: s.totalRequests.Load(),
		StartedAt:     s.startedAt,
	}
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	ready := s.isReady()
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		brand := html.EscapeString(s.cfg.GetBrandName())
		stateTxt := "Starting..."
		if ready {
			stateTxt = "Online &amp; Ready"
		}
		if s.cfg.IsMaintenanceMode() {
			stateTxt = "Maintenance Mode"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#090d16;color:#f1f5f9;font-family:system-ui,sans-serif;padding:20px}.card{max-width:440px;width:100%%;background:#111827;border:1px solid rgba(148,163,184,.18);border-radius:16px;padding:26px;text-align:center}.btn{display:inline-block;margin-top:16px;padding:10px 18px;border-radius:10px;background:#38bdf8;color:#fff;text-decoration:none;font-weight:600}</style></head><body><div class="card"><h1 style="margin:0 0 8px">%s</h1><p style="color:#94a3b8;margin:0 0 12px">Status: <b>%s</b></p><p style="color:#94a3b8;font-size:.9rem;margin:0">High-speed Telegram MTProto Direct Link &amp; Streaming Server</p><a class="btn" href="/admin">Open Admin Panel</a></div></body></html>`, brand, brand, stateTxt)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"service": "tg-dirl",
		"ready":   ready,
	})
}

func (s *Server) supportsLarge() bool {
	if s.adminPool != nil {
		return s.adminPool.HasUserWorkers()
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	ready := s.isReady()
	if !ready {
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	supportsLarge := s.supportsLarge()
	mode := "full"
	if s.cfg.IsWorkerMode() {
		mode = "worker"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":         map[bool]string{true: "ok", false: "starting"}[ready],
		"ready":          ready,
		"mode":           mode,
		"supports_large": supportsLarge,
		"active_streams": s.activeStreams.Load(),
		"uptime_sec":     int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) isReady() bool {
	if s.readyFn == nil {
		return true
	}
	return s.readyFn()
}

func (s *Server) handleDownload(disposition string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isPreviewCrawler(r.UserAgent()) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.totalRequests.Add(1)

		token := r.PathValue("token")
		msgID, err := s.signer.Verify(token)
		if err != nil {
			if errors.Is(err, tgcrypto.ErrExpiredToken) {
				writeNoStoreError(w, "Download link has expired.", http.StatusGone)
				return
			}
			writeNoStoreError(w, "Invalid download link.", http.StatusForbidden)
			return
		}

		meta, err := s.metaLookup.Get(r.Context(), msgID)
		if err != nil {
			if errors.Is(err, tginternal.ErrMessageNotFound) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
				writeNoStoreError(w, "File not found or deleted.", http.StatusNotFound)
				return
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			s.log.Warn("Metadata lookup failed", zap.Int("msg_id", msgID), zap.Error(err))
			writeNoStoreError(w, "Failed to retrieve file metadata.", http.StatusBadGateway)
			return
		}

		if s.maybeRedirectWorker(w, r, meta, true) {
			return
		}
		if meta.Size > s.cfg.GetLargeFileThreshold() && s.adminPool != nil && !s.supportsLarge() {
			writeNoStoreError(w, "File exceeds 2 GB bot limit and no user session is active on this node.", http.StatusServiceUnavailable)
			return
		}

		etag := meta.ETag
		if etag == "" {
			etag = fmt.Sprintf(`"tg-%d-%d"`, meta.MsgID, meta.Size)
		}

		h := w.Header()
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Type", meta.MimeType)
		h.Set("Content-Disposition", tgcrypto.ContentDisposition(disposition, meta.FileName))
		h.Set("ETag", etag)
		h.Set("Last-Modified", meta.ModTime.UTC().Format(http.TimeFormat))
		h.Set("Cache-Control", "private, no-transform, max-age=3600")
		h.Set("X-Content-Type-Options", "nosniff")

		if MatchesIfNoneMatch(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		rangeHdr := r.Header.Get("Range")
		if rangeHdr != "" && !CheckIfRange(r.Header.Get("If-Range"), etag, meta.ModTime) {
			rangeHdr = ""
		}

		br, hasRange, err := ParseRange(rangeHdr, meta.Size)
		if err != nil {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", meta.Size))
			http.Error(w, "Requested range not satisfiable.", http.StatusRequestedRangeNotSatisfiable)
			return
		}

		length := br.Length()
		h.Set("Content-Length", strconv.FormatInt(length, 10))
		if hasRange {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", br.Start, br.End, meta.Size))
		}

		if r.Method == http.MethodHead {
			if hasRange {
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.WriteHeader(http.StatusOK)
			}
			return
		}

		if meta.Size == 0 {
			w.WriteHeader(http.StatusOK)
			return
		}

		clientIP := extractClientIP(r)
		releaseSlot, ok := s.acquireStreamSlot(clientIP)
		if !ok {
			h.Set("Retry-After", "5")
			http.Error(w, "Too many concurrent streams. Reduce connection threads or retry shortly.", http.StatusTooManyRequests)
			return
		}
		defer releaseSlot()

		if hasRange {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}

		if s.state != nil && br.Start == 0 {
			s.state.IncrementDownload(msgID)
		}

		written, streamErr := s.streamer.StreamRange(r.Context(), w, meta, br.Start, br.End)
		s.bytesServed.Add(written)
		if streamErr != nil && !errors.Is(streamErr, context.Canceled) {
			if errors.Is(streamErr, tginternal.ErrUserSessionRequired) {
				s.log.Warn("Stream rejected: user session required for >2GB file", zap.Int("msg_id", msgID), zap.Int64("size", meta.Size))
				return
			}
			s.log.Warn("Stream ended with error",
				zap.Int("msg_id", msgID),
				zap.Int64("start", br.Start),
				zap.Int64("end", br.End),
				zap.Int64("written", written),
				zap.Error(streamErr),
			)
		}
	}
}

func (s *Server) acquireStreamSlot(clientIP string) (func(), bool) {
	maxConcurrent := s.cfg.GetMaxConcurrentStreams()
	maxPerIP := s.cfg.GetMaxStreamsPerIP()

	s.ipMu.Lock()
	defer s.ipMu.Unlock()

	if int(s.activeStreams.Load()) >= maxConcurrent {
		return nil, false
	}
	if s.ipStreams[clientIP] >= maxPerIP {
		return nil, false
	}

	s.activeStreams.Add(1)
	s.ipStreams[clientIP]++

	return func() {
		s.activeStreams.Add(-1)
		s.ipMu.Lock()
		if cur := s.ipStreams[clientIP]; cur <= 1 {
			delete(s.ipStreams, clientIP)
		} else {
			s.ipStreams[clientIP] = cur - 1
		}
		s.ipMu.Unlock()
	}, true
}

func extractClientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) maybeRedirectWorker(w http.ResponseWriter, r *http.Request, meta *tginternal.FileMeta, allowSplit bool) bool {
	if s.cfg.IsWorkerMode() || s.nodes == nil || meta == nil {
		return false
	}
	if r.URL.Query().Get("local") == "1" || isPreviewCrawler(r.UserAgent()) {
		return false
	}
	mode := s.cfg.GetWorkerRoutingMode()
	var target string
	var ok bool
	includeSelf := s.cfg.GetWorkerIncludeSelf()
	threshold := s.cfg.GetLargeFileThreshold()
	switch mode {
	case "redirect":
		target, ok = s.nodes.PickRedirectTarget(meta.Size, threshold, includeSelf, s.activeStreams.Load())
	case "split":
		// Keep HEAD and initial un-ranged GET local so FDM keeps the main host URL
		// while explicit Range segments distribute round-robin across eligible workers.
		if !allowSplit || r.Method != http.MethodGet || strings.TrimSpace(r.Header.Get("Range")) == "" {
			return false
		}
		target, ok = s.nodes.PickSplitTarget(meta.Size, threshold, includeSelf)
	default:
		return false
	}
	if !ok {
		return false
	}
	dest := strings.TrimRight(target, "/") + r.URL.EscapedPath()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-TgDirl-Routed", target)
	http.Redirect(w, r, dest, http.StatusTemporaryRedirect)
	return true
}

func writeNoStoreError(w http.ResponseWriter, msg string, status int) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, msg, status)
}

func isPreviewCrawler(ua string) bool {
	if ua == "" {
		return false
	}
	lower := strings.ToLower(ua)
	for _, bot := range []string{
		"telegrambot",
		"twitterbot",
		"facebookexternalhit",
		"discordbot",
		"slackbot",
		"whatsapp",
	} {
		if strings.Contains(lower, bot) {
			return true
		}
	}
	return false
}
