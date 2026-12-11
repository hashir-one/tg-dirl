package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/bot"
	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/db"
	"tg-dirl/internal/state"
	"tg-dirl/internal/stream"
	tginternal "tg-dirl/internal/tg"
	"tg-dirl/internal/version"
	"tg-dirl/internal/web"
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

// BoundaryWarmer optionally pre-populates chunk 0 and tail container chunks into RAM asynchronously.
type BoundaryWarmer interface {
	WarmBoundaryChunks(ctx context.Context, meta *tginternal.FileMeta)
}

// TelemetryProvider optionally exposes rolling MTProto transfer metrics.
type TelemetryProvider interface {
	TransferTelemetry() stream.TransferTelemetry
}

type streamerAdapter struct {
	s *stream.Streamer
}

func (a streamerAdapter) StreamRange(ctx context.Context, w http.ResponseWriter, meta *tginternal.FileMeta, start, end int64) (int64, error) {
	return a.s.StreamRange(ctx, w, meta, start, end)
}

func (a streamerAdapter) WarmBoundaryChunks(ctx context.Context, meta *tginternal.FileMeta) {
	if a.s != nil {
		a.s.WarmBoundaryChunks(ctx, meta)
	}
}

func (a streamerAdapter) TransferTelemetry() stream.TransferTelemetry {
	if a.s != nil {
		return a.s.TransferTelemetry()
	}
	return stream.TransferTelemetry{}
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
	botUserFn  func() string
	apkPubFn   AppAPKPublisher
	hbNotifyFn func()
	adminMux   *http.ServeMux
	ssoMu      sync.Mutex
	ssoUsed    map[string]time.Time

	httpServer *http.Server
	startedAt  time.Time

	activeStreams   atomic.Int64
	activeInline    atomic.Int64
	activeDownloads atomic.Int64
	bytesServed     atomic.Int64
	totalRequests   atomic.Int64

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
	mux.HandleFunc("GET /sso/{token}", s.handleDynamicAdminSSO)
	mux.HandleFunc("GET /download/auroraplay.apk", s.handleAppAPKDownload)
	mux.HandleFunc("GET /download/auroraflix.apk", s.handleAppAPKDownload)
	mux.HandleFunc("GET /download/app", s.handleAppAPKDownload)
	mux.HandleFunc("GET /app/AuroraPlay.apk", s.handleAppAPKDownload)
	mux.HandleFunc("GET /app/AuroraFlix.apk", s.handleAppAPKDownload)
	mux.HandleFunc("GET /api/public/updates", s.handlePublicUpdates)
	mux.HandleFunc("GET /robots.txt", s.handleRobotsTxt)
	mux.HandleFunc("POST /internal/cluster/heartbeat", s.handleClusterHeartbeat)

	// Relocated & dynamically prefix-dispatched Admin Panel (legacy /admin returns 404).
	adminMux := http.NewServeMux()
	adminMux.HandleFunc("GET /", s.handleAdminPage)
	adminMux.HandleFunc("GET /sso", s.handleAdminSSO)
	adminMux.HandleFunc("POST /api/login", s.handleAdminLogin)
	adminMux.HandleFunc("POST /api/logout", s.handleAdminLogout)
	adminMux.HandleFunc("GET /api/overview", s.requireAdmin(s.handleAdminOverview))
	adminMux.HandleFunc("GET /api/settings", s.requireAdmin(s.handleAdminGetSettings))
	adminMux.HandleFunc("PUT /api/settings", s.requireAdmin(s.handleAdminUpdateSettings))
	adminMux.HandleFunc("POST /api/settings/reset", s.requireAdmin(s.handleAdminResetSettings))
	adminMux.HandleFunc("POST /api/app-release", s.requireAdmin(s.handleAdminUploadAppRelease))
	adminMux.HandleFunc("POST /api/workers/ping", s.requireAdmin(s.handleAdminPingWorkers))
	adminMux.HandleFunc("POST /api/workers/{id}/clear-cooldown", s.requireAdmin(s.handleAdminClearCooldown))
	adminMux.HandleFunc("POST /api/remote-workers/probe", s.requireAdmin(s.handleAdminProbeRemoteWorkers))
	adminMux.HandleFunc("POST /api/keepalive/ping", s.requireAdmin(s.handleAdminPingKeepAlive))
	adminMux.HandleFunc("GET /api/remote-workers/sso", s.requireAdmin(s.handleAdminRemoteWorkerSSO))
	adminMux.HandleFunc("GET /api/files", s.requireAdmin(s.handleAdminListFiles))
	adminMux.HandleFunc("DELETE /api/files/{msgID}", s.requireAdmin(s.handleAdminDeleteFile))
	adminMux.HandleFunc("GET /api/logs", s.requireAdmin(s.handleAdminLogs))
	adminMux.HandleFunc("POST /api/catalog/sync", s.requireAdmin(s.handleAdminCatalogSync))
	adminMux.HandleFunc("GET /api/catalog/sources", s.requireAdmin(s.handleAdminListCatalogSources))
	adminMux.HandleFunc("POST /api/catalog/sources", s.requireAdmin(s.handleAdminAddCatalogSource))
	adminMux.HandleFunc("POST /api/catalog/sources/{id}/sync", s.requireAdmin(s.handleAdminSyncCatalogSource))
	adminMux.HandleFunc("POST /api/catalog/sources/{id}/pause", s.requireAdmin(s.handleAdminPauseCatalogSource))
	adminMux.HandleFunc("DELETE /api/catalog/sources/{id}", s.requireAdmin(s.handleAdminDeleteCatalogSource))
	adminMux.HandleFunc("GET /api/app-users", s.requireAdmin(s.handleAdminListAppUsers))
	adminMux.HandleFunc("POST /api/app-users/{username}/toggle", s.requireAdmin(s.handleAdminToggleAppUser))
	s.adminMux = adminMux

	// AuroraPlay native Android catalog & sync endpoints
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

	topHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		adminBase := s.cfg.GetAdminPath()
		if adminBase != "" && (r.URL.Path == adminBase || strings.HasPrefix(r.URL.Path, adminBase+"/")) {
			trimmed := strings.TrimPrefix(r.URL.Path, adminBase)
			if trimmed == "" {
				trimmed = "/"
			}
			r2 := r.Clone(r.Context())
			u2 := *r.URL
			u2.Path = trimmed
			if r.URL.RawPath != "" {
				rawTrimmed := strings.TrimPrefix(r.URL.RawPath, adminBase)
				if rawTrimmed == "" {
					rawTrimmed = "/"
				}
				u2.RawPath = rawTrimmed
			}
			r2.URL = &u2
			adminMux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})

	s.httpServer = &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           gzipMiddleware(topHandler),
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
		if s.cfg.IsWorkerMode() {
			brand := html.EscapeString(s.cfg.GetBrandName())
			buildInfo := version.Current()
			verLabel := html.EscapeString(buildInfo.Label)
			stateTxt := "Edge Worker Starting..."
			if ready {
				stateTxt = "Edge Stream Worker &bull; Online"
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s Edge Worker</title><style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#040406;color:#f8fafc;font-family:system-ui,sans-serif;padding:20px}.card{max-width:440px;width:100%%;background:rgba(15,16,22,.82);border:1px solid rgba(212,175,55,.28);border-radius:18px;padding:28px;text-align:center}.badge{display:inline-block;margin-top:12px;padding:6px 12px;border-radius:999px;background:rgba(212,175,55,.15);color:#f6df8a;font-size:.82rem;font-weight:700}.ver{margin-top:12px;color:#94a3b8;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.78rem}</style></head><body><div class="card"><h1 style="margin:0 0 8px">%s</h1><p style="color:#94a3b8;font-size:.92rem;margin:0">Distributed MTProto Range Streaming Node</p><div class="badge">%s</div><div class="ver">Build %s</div></div></body></html>`, brand, brand, stateTxt, verLabel)
			return
		}

		statusTxt := "Cluster Online"
		if !ready {
			statusTxt = "Starting Cluster..."
		}
		if s.cfg.IsMaintenanceMode() {
			statusTxt = "Maintenance Mode"
		}

		origin := s.cfg.GetBaseURL()
		if origin == "" && r.Host != "" {
			scheme := "https"
			if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "http"
			}
			origin = scheme + "://" + r.Host
		}

		var botUser, tgURL string
		if s.botUserFn != nil {
			botUser = strings.TrimPrefix(strings.TrimSpace(s.botUserFn()), "@")
			if botUser != "" {
				tgURL = "https://t.me/" + url.PathEscape(botUser) + "?start=app"
			}
		}

		rel, hasAPK, _ := s.inspectAPKAvailability()
		var apkDLURL, apkSizeTxt string
		if hasAPK {
			apkDLURL = "/download/auroraplay.apk"
			if rel.Size > 0 {
				apkSizeTxt = fmt.Sprintf("%.1f MB", float64(rel.Size)/(1024*1024))
			}
		}

		stats, pubItems, healthyBots, clusterNodes := s.gatherPublicSnapshot(r.Context())

		pageHTML := web.RenderHomeHTML(web.HomeViewData{
			BrandName:       s.cfg.GetBrandName(),
			StatusText:      statusTxt,
			IsOnline:        ready,
			MaintenanceMode: s.cfg.IsMaintenanceMode(),
			ServerOrigin:    origin,
			BotUsername:     botUser,
			TelegramBotURL:  tgURL,
			AppVersion:      rel.Version,
			APKDownloadURL:  apkDLURL,
			APKSizeText:     apkSizeTxt,
			APKSHA256:       rel.SHA256,
			ReleaseNotes:    rel.ReleaseNotes,
			MoviesCount:     formatIntWithCommas(stats.Movies),
			SeriesCount:     formatIntWithCommas(stats.Series),
			IndexedFiles:    formatIntWithCommas(stats.IndexedFiles),
			RawMovies:       stats.Movies,
			RawSeries:       stats.Series,
			RawFiles:        stats.IndexedFiles,
			HealthyBots:     healthyBots,
			ClusterNodes:    clusterNodes,
			Year:            time.Now().UTC().Format("2006"),
			Updates:         pubItems,
		})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(pageHTML))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"service": "tg-dirl",
		"ready":   ready,
	})
}

func (s *Server) handleRobotsTxt(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
}

func (s *Server) gatherPublicSnapshot(ctx context.Context) (db.CatalogPublicStats, []web.PublicIndexItem, int, int) {
	var stats db.CatalogPublicStats
	if sp, ok := s.catalog.(interface {
		PublicStats(context.Context) (db.CatalogPublicStats, error)
	}); ok {
		if st, err := sp.PublicStats(ctx); err == nil {
			stats = st
		}
	}

	var items []web.PublicIndexItem
	if up, ok := s.catalog.(interface {
		PublicUpdates(context.Context, int) ([]db.CatalogPublicUpdate, error)
	}); ok {
		if list, err := up.PublicUpdates(ctx, 12); err == nil && len(list) > 0 {
			now := time.Now().UTC()
			items = make([]web.PublicIndexItem, 0, len(list))
			for _, u := range list {
				items = append(items, web.PublicIndexItem{
					Title:        u.Title,
					MediaType:    u.MediaType,
					Year:         u.Year,
					Rating:       u.Rating,
					QualityLabel: u.QualityLabel,
					PosterURL:    u.PosterURL,
					BackdropURL:  u.BackdropURL,
					TimeAgo:      web.FormatRelativeTime(u.UpdatedAt, now),
				})
			}
		}
	}

	healthyBots := 0
	if s.adminPool != nil {
		for _, snap := range s.adminPool.Snapshots() {
			if snap.Healthy {
				healthyBots++
			}
		}
	}
	clusterNodes := 1
	if s.nodes != nil {
		for _, rn := range s.nodes.Statuses() {
			if rn.Healthy {
				clusterNodes++
				healthyBots += rn.BotWorkers
			}
		}
	}
	return stats, items, healthyBots, clusterNodes
}

func (s *Server) handlePublicUpdates(w http.ResponseWriter, r *http.Request) {
	stats, items, healthyBots, clusterNodes := s.gatherPublicSnapshot(r.Context())
	if items == nil {
		items = []web.PublicIndexItem{}
	}
	w.Header().Set("Cache-Control", "public, max-age=15")
	writeJSON(w, http.StatusOK, map[string]any{
		"movies":        stats.Movies,
		"series":        stats.Series,
		"total_titles":  stats.TotalTitles,
		"indexed_files": stats.IndexedFiles,
		"healthy_bots":  healthyBots,
		"cluster_nodes": clusterNodes,
		"updates":       items,
	})
}

func formatIntWithCommas(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// AttachHeartbeatNotifier registers a callback notified when active stream counts shift.
func (s *Server) AttachHeartbeatNotifier(fn func()) {
	s.hbNotifyFn = fn
}

func (s *Server) notifyHeartbeat() {
	if s.hbNotifyFn != nil {
		s.hbNotifyFn()
	}
}

func (s *Server) collectTransferTelemetry() stream.TransferTelemetry {
	if tp, ok := s.streamer.(TelemetryProvider); ok {
		return tp.TransferTelemetry()
	}
	if tp, ok := s.cacheCtrl.(TelemetryProvider); ok {
		return tp.TransferTelemetry()
	}
	return stream.TransferTelemetry{}
}

func (s *Server) collectBotHealthSummary() (total, ready, cooldown int) {
	if s.adminPool == nil {
		return 0, 0, 0
	}
	if summary, ok := s.adminPool.(interface{ BotHealthSummary() (int, int, int) }); ok {
		return summary.BotHealthSummary()
	}
	snaps := s.adminPool.Snapshots()
	total = len(snaps)
	for _, snap := range snaps {
		if snap.Healthy {
			ready++
		} else {
			cooldown++
		}
	}
	return total, ready, cooldown
}

// BuildHeartbeatPayload builds the rich node telemetry snapshot used by both /healthz and push heartbeats.
func (s *Server) BuildHeartbeatPayload() state.HeartbeatPayload {
	buildInfo := version.Current()
	mode := "full"
	if s.cfg.IsWorkerMode() {
		mode = "worker"
	}
	nodeRole := mode
	if s.cfg.IsStreamAppOnly() {
		nodeRole = state.NodeTierStreamApp
	}
	botTotal, botReady, botCooldown := s.collectBotHealthSummary()
	rssMB, memLimitMB := state.ReadProcessMemoryMB()
	tt := s.collectTransferTelemetry()
	maxInflight := int64(botReady * 4)
	if maxInflight <= 0 && botTotal > 0 {
		maxInflight = int64(botTotal * 4)
	}
	return state.HeartbeatPayload{
		URL:                  strings.TrimRight(s.cfg.GetBaseURL(), "/"),
		Ready:                s.isReady(),
		Mode:                 mode,
		NodeRole:             nodeRole,
		Version:              buildInfo.Version,
		Commit:               buildInfo.Commit,
		VersionLabel:         buildInfo.Label,
		BuildTime:            buildInfo.BuildTime,
		BotWorkers:           botReady,
		BotTotal:             botTotal,
		BotReady:             botReady,
		BotCooldown:          botCooldown,
		ActiveStreams:        s.activeStreams.Load(),
		ActiveInline:         s.activeInline.Load(),
		ActiveDownloads:      s.activeDownloads.Load(),
		MaxConcurrentStreams: s.cfg.GetMaxConcurrentStreams(),
		InflightChunks:       tt.InflightChunks,
		MaxInflight:          maxInflight,
		EWMAChunkBPS:         tt.EWMAChunkBPS,
		EWMATTFBMS:           tt.EWMATTFBMS,
		FloodWaits1m:         tt.FloodWaits1m,
		ErrorRate1m:          tt.ErrorRate1m,
		RSSMB:                rssMB,
		MemLimitMB:           memLimitMB,
	}
}

func (s *Server) handleClusterHeartbeat(w http.ResponseWriter, r *http.Request) {
	if s.cfg.IsWorkerMode() {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid heartbeat body"})
		return
	}
	tsStr := strings.TrimSpace(r.Header.Get("X-Aurora-TS"))
	ts, tsErr := strconv.ParseInt(tsStr, 10, 64)
	sig := strings.TrimSpace(r.Header.Get("X-Aurora-Sig"))
	if tsErr != nil || !s.signer.VerifyClusterPayload(ts, body, sig, 60*time.Second) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid cluster signature"})
		return
	}
	var hb state.HeartbeatPayload
	if err := json.Unmarshal(body, &hb); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "malformed heartbeat json"})
		return
	}
	accepted := s.nodes != nil && s.nodes.ApplyHeartbeat(hb)
	writeJSON(w, http.StatusOK, map[string]any{"accepted": accepted})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	hb := s.BuildHeartbeatPayload()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Aurora-Version", hb.VersionLabel)
	if !hb.Ready {
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":                 map[bool]string{true: "ok", false: "starting"}[hb.Ready],
		"ready":                  hb.Ready,
		"mode":                   hb.Mode,
		"node_role":              hb.NodeRole,
		"version":                hb.Version,
		"commit":                 hb.Commit,
		"version_label":          hb.VersionLabel,
		"build_time":             hb.BuildTime,
		"bot_workers":            hb.BotWorkers,
		"bot_total":              hb.BotTotal,
		"bot_ready":              hb.BotReady,
		"bot_cooldown":           hb.BotCooldown,
		"active_streams":         hb.ActiveStreams,
		"active_inline":          hb.ActiveInline,
		"active_downloads":       hb.ActiveDownloads,
		"max_concurrent_streams": hb.MaxConcurrentStreams,
		"inflight_chunks":        hb.InflightChunks,
		"max_inflight":           hb.MaxInflight,
		"ewma_chunk_bps":         hb.EWMAChunkBPS,
		"ewma_ttfb_ms":           hb.EWMATTFBMS,
		"flood_waits_1m":         hb.FloodWaits1m,
		"error_rate_1m":          hb.ErrorRate1m,
		"rss_mb":                 hb.RSSMB,
		"mem_limit_mb":           hb.MemLimitMB,
		"uptime_sec":             int64(time.Since(s.startedAt).Seconds()),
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
		if s.cfg.IsStreamAppOnly() {
			if disposition == "attachment" {
				writeNoStoreError(w, "Direct downloads are disabled on this AuroraPlay stream node.", http.StatusForbidden)
				return
			}
			if !isAuroraPlayRequest(r) {
				writeNoStoreError(w, "AuroraPlay app User-Agent is required on this stream node.", http.StatusForbidden)
				return
			}
		}
		s.totalRequests.Add(1)

		token := r.PathValue("token")
		_, msgID, vErr := s.signer.VerifyWithChannel(token)
		if vErr != nil {
			if errors.Is(vErr, tgcrypto.ErrExpiredToken) {
				writeNoStoreError(w, "Download link has expired.", http.StatusGone)
				return
			}
			writeNoStoreError(w, "Invalid download link.", http.StatusForbidden)
			return
		}

		isAppStream := disposition == "inline" && isAuroraPlayRequest(r)
		if s.nodes != nil {
			if isAppStream {
				t1, t2 := s.nodes.AppStreamMirrorTiers(s.cfg.GetStreamOverflowPct())
				if len(t1) > 0 {
					w.Header().Set("X-Aurora-Tier1-Mirrors", strings.Join(t1, ","))
				}
				if len(t2) > 0 {
					w.Header().Set("X-Aurora-Overflow-Mirrors", strings.Join(t2, ","))
				}
				combined := make([]string, 0, len(t1)+len(t2))
				combined = append(combined, t1...)
				combined = append(combined, t2...)
				if len(combined) > 0 {
					w.Header().Set("X-Aurora-Mirrors", strings.Join(combined, ","))
				}
			} else if disposition == "inline" {
				if mirrors := s.nodes.HealthyWatchMirrors(); len(mirrors) > 0 {
					w.Header().Set("X-Aurora-Mirrors", strings.Join(mirrors, ","))
				}
			} else if mirrors := s.nodes.HealthyDownloadMirrors(); len(mirrors) > 0 {
				w.Header().Set("X-Aurora-Mirrors", strings.Join(mirrors, ","))
			}
		}

		// Fast pre-redirect check: avoid burning primary bot Telegram RPC quota before 307 offload,
		// while keeping small inline container/seek probes (<= 512 KiB) local for ~0.3s startup.
		if s.shouldPreRedirect(r, disposition) {
			if s.maybeRedirectWorkerWithClass(w, r, msgID, true, disposition == "attachment", disposition, isAppStream) {
				return
			}
		}

		meta, status, errMsg := s.resolveTokenMeta(r.Context(), token, "Download link has expired.", "Invalid download link.")
		if status != 0 {
			writeNoStoreError(w, errMsg, status)
			return
		}
		if meta == nil {
			return
		}

		if !s.isFastInlineProbe(disposition, r.Header.Get("Range")) && s.maybeRedirectWorkerWithClass(w, r, meta.MsgID, true, true, disposition, isAppStream) {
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
		releaseSlot, ok := s.acquireStreamSlot(clientIP, disposition)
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

func (s *Server) acquireStreamSlot(clientIP, disposition string) (func(), bool) {
	maxConcurrent := s.cfg.GetMaxConcurrentStreams()
	maxPerIP := s.cfg.GetMaxStreamsPerIP()

	s.ipMu.Lock()
	if int(s.activeStreams.Load()) >= maxConcurrent {
		s.ipMu.Unlock()
		return nil, false
	}
	if s.ipStreams[clientIP] >= maxPerIP {
		s.ipMu.Unlock()
		return nil, false
	}

	s.activeStreams.Add(1)
	if disposition == "inline" {
		s.activeInline.Add(1)
	} else {
		s.activeDownloads.Add(1)
	}
	s.ipStreams[clientIP]++
	s.ipMu.Unlock()
	s.notifyHeartbeat()

	return func() {
		s.activeStreams.Add(-1)
		if disposition == "inline" {
			s.activeInline.Add(-1)
		} else {
			s.activeDownloads.Add(-1)
		}
		s.ipMu.Lock()
		if cur := s.ipStreams[clientIP]; cur <= 1 {
			delete(s.ipStreams, clientIP)
		} else {
			s.ipStreams[clientIP] = cur - 1
		}
		s.ipMu.Unlock()
		s.notifyHeartbeat()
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

func (s *Server) isFastInlineProbe(disposition, rangeHdr string) bool {
	if disposition != "inline" || s.cfg.IsMaintenanceMode() || s.activeStreams.Load() >= 10 {
		return false
	}
	trimmed := strings.TrimSpace(rangeHdr)
	if !strings.HasPrefix(trimmed, "bytes=") {
		return false
	}
	spec := strings.TrimPrefix(trimmed, "bytes=")
	dash := strings.IndexByte(spec, '-')
	if dash <= 0 || dash >= len(spec)-1 {
		return false
	}
	start, err1 := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	end, err2 := strconv.ParseInt(strings.TrimSpace(spec[dash+1:]), 10, 64)
	if err1 != nil || err2 != nil || start < 0 || end < start {
		return false
	}
	return (end - start + 1) <= 524288 // Serve <= 512 KiB probes (EBML/moov/Cues/subtitles) locally (~0.3s)
}

func (s *Server) shouldPreRedirect(r *http.Request, disposition string) bool {
	if s.cfg.IsWorkerMode() || s.nodes == nil || r.Method != http.MethodGet {
		return false
	}
	if r.URL.Query().Get("local") == "1" || isPreviewCrawler(r.UserAgent()) {
		return false
	}
	if s.isFastInlineProbe(disposition, r.Header.Get("Range")) {
		return false
	}
	if s.cfg.GetWorkerIncludeSelf() && strings.TrimSpace(r.Header.Get("Range")) == "" {
		return false
	}
	return true
}

func isOpenEndedRange(rangeHdr string) bool {
	trimmed := strings.TrimSpace(rangeHdr)
	if trimmed == "" {
		return true
	}
	if !strings.HasPrefix(trimmed, "bytes=") {
		return false
	}
	spec := strings.TrimPrefix(trimmed, "bytes=")
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return false
	}
	return strings.TrimSpace(spec[dash+1:]) == ""
}

func (s *Server) maybeRedirectWorkerDirect(w http.ResponseWriter, r *http.Request, allowSplit, strictNoWorkers503, isAppStream bool) bool {
	return s.maybeRedirectWorkerWithClass(w, r, 0, allowSplit, strictNoWorkers503, "attachment", isAppStream)
}

func (s *Server) maybeRedirectWorkerWithClass(w http.ResponseWriter, r *http.Request, msgID int, allowSplit, strictNoWorkers503 bool, disposition string, isAppStream bool) bool {
	if s.cfg.IsWorkerMode() || s.nodes == nil {
		return false
	}
	if r.URL.Query().Get("local") == "1" || isPreviewCrawler(r.UserAgent()) {
		return false
	}
	mode := s.cfg.GetWorkerRoutingMode()
	includeSelf := s.cfg.GetWorkerIncludeSelf()
	if mode == "split" && (!allowSplit || r.Method != http.MethodGet || (includeSelf && strings.TrimSpace(r.Header.Get("Range")) == "")) {
		return false
	}
	var target string
	var ok bool
	if isAppStream {
		target, ok = s.nodes.PickAppStreamTarget(mode, includeSelf, s.activeStreams.Load(), s.cfg.GetStreamOverflowPct())
	} else if disposition == "inline" {
		if msgID > 0 && isOpenEndedRange(r.Header.Get("Range")) {
			affinityKey := extractClientIP(r) + "|" + strconv.Itoa(msgID)
			target, ok = s.nodes.PickAffinityTarget(mode, state.TrafficClassWatch, affinityKey, includeSelf, s.activeStreams.Load())
		} else {
			target, ok = s.nodes.PickTier2TargetForClass(mode, state.TrafficClassWatch, includeSelf, s.activeStreams.Load())
		}
	} else {
		target, ok = s.nodes.PickTier2TargetForClass(mode, state.TrafficClassDownload, includeSelf, s.activeStreams.Load())
	}
	if !ok {
		hasRemote := len(s.cfg.GetWorkerNodes()) > 0 || (isAppStream && len(s.cfg.GetStreamWorkerNodes()) > 0)
		if (mode == "redirect" || mode == "split") && strictNoWorkers503 && !includeSelf && allowSplit && r.Method == http.MethodGet && hasRemote {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Remote download workers are temporarily unavailable. Please retry shortly.", http.StatusServiceUnavailable)
			return true
		}
		return false
	}
	s.nodes.RecordDispatch(target)
	dest := strings.TrimRight(target, "/") + r.URL.EscapedPath()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-TgDirl-Routed", target)
	http.Redirect(w, r, dest, http.StatusTemporaryRedirect)
	return true
}

func (s *Server) maybeRedirectWorker(w http.ResponseWriter, r *http.Request, meta *tginternal.FileMeta, allowSplit, isAppStream bool) bool {
	if s.cfg.IsWorkerMode() || s.nodes == nil || meta == nil {
		return false
	}
	if r.URL.Query().Get("local") == "1" || isPreviewCrawler(r.UserAgent()) {
		return false
	}
	return s.maybeRedirectWorkerWithClass(w, r, meta.MsgID, allowSplit, true, "attachment", isAppStream)
}

func isAuroraPlayRequest(r *http.Request) bool {
	return r != nil && strings.Contains(r.UserAgent(), "AuroraPlay/")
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
