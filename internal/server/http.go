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

// ChannelMetaLookup optionally extends MetaLookup for non-primary archive channel IDs.
type ChannelMetaLookup interface {
	GetInChannel(ctx context.Context, channelID int64, msgID int) (*tginternal.FileMeta, error)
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
	catalog   CatalogProvider
	appDB     AppUserDatabase
	loginLim  *loginLimiter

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
	mux.HandleFunc("GET /admin/api/files", s.requireAdmin(s.handleAdminListFiles))
	mux.HandleFunc("DELETE /admin/api/files/{msgID}", s.requireAdmin(s.handleAdminDeleteFile))
	mux.HandleFunc("GET /admin/api/logs", s.requireAdmin(s.handleAdminLogs))
	mux.HandleFunc("POST /admin/api/catalog/sync", s.requireAdmin(s.handleAdminCatalogSync))
	mux.HandleFunc("GET /admin/api/catalog/sources", s.requireAdmin(s.handleAdminListCatalogSources))
	mux.HandleFunc("POST /admin/api/catalog/sources", s.requireAdmin(s.handleAdminAddCatalogSource))
	mux.HandleFunc("POST /admin/api/catalog/sources/{id}/sync", s.requireAdmin(s.handleAdminSyncCatalogSource))
	mux.HandleFunc("POST /admin/api/catalog/sources/{id}/pause", s.requireAdmin(s.handleAdminPauseCatalogSource))
	mux.HandleFunc("DELETE /admin/api/catalog/sources/{id}", s.requireAdmin(s.handleAdminDeleteCatalogSource))
	mux.HandleFunc("GET /admin/api/app-users", s.requireAdmin(s.handleAdminListAppUsers))
	mux.HandleFunc("POST /admin/api/app-users/{username}/toggle", s.requireAdmin(s.handleAdminToggleAppUser))

	// AuroraFlix native Android catalog & sync endpoints
	mux.HandleFunc("GET /api/app/info", s.handleAppInfo)
	mux.HandleFunc("POST /api/app/register", s.handleAppRegister)
	mux.HandleFunc("POST /api/app/login", s.handleAppLogin)
	mux.HandleFunc("GET /api/app/home", s.requireApp(s.handleAppHome))
	mux.HandleFunc("GET /api/app/catalog", s.requireApp(s.handleAppCatalog))
	mux.HandleFunc("GET /api/app/title/{id}", s.requireApp(s.handleAppTitleDetail))
	mux.HandleFunc("GET /api/app/thumb/{msgID}", s.requireApp(s.handleAppThumb))
	mux.HandleFunc("POST /api/app/progress", s.requireApp(s.handleAppProgress))
	mux.HandleFunc("DELETE /api/app/progress/{titleId}", s.requireApp(s.handleAppDeleteProgress))
	mux.HandleFunc("POST /api/app/watchlist/{titleId}", s.requireApp(s.handleAppSetWatchlist))
	mux.HandleFunc("DELETE /api/app/watchlist/{titleId}", s.requireApp(s.handleAppSetWatchlist))
	mux.HandleFunc("GET /api/app/profiles", s.requireApp(s.handleAppListProfiles))
	mux.HandleFunc("POST /api/app/profiles", s.requireApp(s.handleAppCreateProfile))
	mux.HandleFunc("PUT /api/app/profiles/{id}", s.requireApp(s.handleAppUpdateProfile))
	mux.HandleFunc("DELETE /api/app/profiles/{id}", s.requireApp(s.handleAppDeleteProfile))
	mux.HandleFunc("POST /api/app/profiles/{id}/verify-pin", s.requireApp(s.handleAppVerifyProfilePIN))
	mux.HandleFunc("POST /api/app/password", s.requireApp(s.handleAppChangePassword))
	mux.HandleFunc("POST /api/app/sync", s.requireApp(s.handleAppSync))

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

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	ready := s.isReady()
	if !ready {
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	mode := "full"
	if s.cfg.IsWorkerMode() {
		mode = "worker"
	}
	botWorkers := 0
	if s.adminPool != nil {
		for _, snap := range s.adminPool.Snapshots() {
			if snap.Healthy {
				botWorkers++
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":         map[bool]string{true: "ok", false: "starting"}[ready],
		"ready":          ready,
		"mode":           mode,
		"bot_workers":    botWorkers,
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

func (s *Server) resolveTokenMeta(ctx context.Context, token, expiredMsg, invalidMsg string) (*tginternal.FileMeta, int, string) {
	channelID, msgID, err := s.signer.VerifyWithChannel(token)
	if err != nil {
		if errors.Is(err, tgcrypto.ErrExpiredToken) {
			return nil, http.StatusGone, expiredMsg
		}
		return nil, http.StatusForbidden, invalidMsg
	}

	var meta *tginternal.FileMeta
	if chLookup, ok := s.metaLookup.(ChannelMetaLookup); ok && channelID > 0 {
		meta, err = chLookup.GetInChannel(ctx, channelID, msgID)
	} else {
		meta, err = s.metaLookup.Get(ctx, msgID)
	}
	if err != nil {
		if errors.Is(err, tginternal.ErrMessageNotFound) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return nil, http.StatusNotFound, "File not found or deleted."
		}
		if errors.Is(err, context.Canceled) {
			return nil, 0, ""
		}
		s.log.Warn("Metadata lookup failed", zap.Int64("channel_id", channelID), zap.Int("msg_id", msgID), zap.Error(err))
		return nil, http.StatusBadGateway, "Failed to retrieve file metadata."
	}
	return meta, 0, ""
}

func (s *Server) handleDownload(disposition string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isPreviewCrawler(r.UserAgent()) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.totalRequests.Add(1)

		token := r.PathValue("token")
		meta, status, errMsg := s.resolveTokenMeta(r.Context(), token, "Download link has expired.", "Invalid download link.")
		if status != 0 {
			writeNoStoreError(w, errMsg, status)
			return
		}
		if meta == nil {
			return
		}

		if s.maybeRedirectWorker(w, r, meta, true) {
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
			s.state.IncrementDownload(meta.MsgID)
		}

		written, streamErr := s.streamer.StreamRange(r.Context(), w, meta, br.Start, br.End)
		s.bytesServed.Add(written)
		if s.state != nil && written > 0 {
			s.state.RecordBytesStreamed(meta.MsgID, written)
		}
		if streamErr != nil && !errors.Is(streamErr, context.Canceled) {
			s.log.Warn("Stream ended with error",
				zap.Int64("channel_id", meta.ChannelID),
				zap.Int("msg_id", meta.MsgID),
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
	switch mode {
	case "redirect":
		target, ok = s.nodes.PickRedirectTarget(includeSelf, s.activeStreams.Load())
	case "split":
		// Keep HEAD local in split mode so FDM/IDM always retain the main host URL
		// while distributing GET downloads (including un-ranged GET when includeSelf=false) to workers.
		if !allowSplit || r.Method != http.MethodGet {
			return false
		}
		if includeSelf && strings.TrimSpace(r.Header.Get("Range")) == "" {
			return false
		}
		target, ok = s.nodes.PickSplitTarget(includeSelf)
	default:
		return false
	}
	if !ok {
		// When main is strictly coordinator-only (includeSelf=false) with configured workers,
		// never silently fall back to downloading/streaming chunks on the main bot.
		if !includeSelf && allowSplit && r.Method == http.MethodGet && len(s.cfg.GetWorkerNodes()) > 0 {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Remote download workers are temporarily unavailable. Please retry shortly.", http.StatusServiceUnavailable)
			return true
		}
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
