package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/config"
	"tg-dirl/internal/db"
	"tg-dirl/internal/state"
	tginternal "tg-dirl/internal/tg"
	"tg-dirl/internal/web"
)

const (
	adminCookieName   = "tgdirl_admin_session"
	adminSessionTTL   = 24 * time.Hour
	maxLoginFailures  = 10
	loginFailureReset = 5 * time.Minute
)

// AdminPool exposes worker diagnostics and cooldown controls to the Admin Panel.
type AdminPool interface {
	Snapshots() []tginternal.WorkerSnapshot
	PingWorkers(ctx context.Context) []tginternal.WorkerPing
	ClearWorkerCooldown(id string) bool
}

// CacheController exposes chunk cache telemetry and runtime resizing.
type CacheController interface {
	CacheStats() (entries int, capacityMB int, hits, misses int64)
	ResizeCache(maxMB int)
}

type loginAttempt struct {
	fails   int
	resetAt time.Time
}

type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]loginAttempt
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: make(map[string]loginAttempt)}
}

func (l *loginLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.attempts[ip]
	if !ok || now.After(a.resetAt) {
		return true
	}
	return a.fails < maxLoginFailures
}

func (l *loginLimiter) record(ip string, success bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if success {
		delete(l.attempts, ip)
		return
	}
	a, ok := l.attempts[ip]
	if !ok || now.After(a.resetAt) {
		l.attempts[ip] = loginAttempt{fails: 1, resetAt: now.Add(loginFailureReset)}
		return
	}
	a.fails++
	l.attempts[ip] = a
}

// AttachAdmin wires live telemetry, worker management, remote nodes, and cache controls onto Server.
func (s *Server) AttachAdmin(st *state.Store, pool AdminPool, cacheCtrl CacheController, nodes ...*state.NodePool) {
	s.state = st
	s.adminPool = pool
	s.cacheCtrl = cacheCtrl
	if len(nodes) > 0 && nodes[0] != nil {
		s.nodes = nodes[0]
	}
}

// AttachKeepAlive attaches the background keep-alive pinger to Admin endpoints.
func (s *Server) AttachKeepAlive(ka *state.KeepAlivePinger) {
	s.keepAlive = ka
}

func (s *Server) handleAdminPage(w http.ResponseWriter, _ *http.Request) {
	html, err := web.AdminHTML()
	if err != nil {
		http.Error(w, "Admin UI unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
}

func (s *Server) handleAdminSSO(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	sub, err := s.signer.VerifyAdminSession(tok)
	if err != nil || !strings.HasPrefix(sub, "owner:") {
		http.Error(w, "Invalid or expired admin login link. Run /admin again in Telegram.", http.StatusForbidden)
		return
	}

	sessTok, err := s.signer.SignAdminSession(sub, adminSessionTTL)
	if err != nil {
		http.Error(w, "Failed to issue admin session", http.StatusInternalServerError)
		return
	}
	s.setAdminCookie(w, r, sessTok, int(adminSessionTTL.Seconds()))
	http.Redirect(w, r, "/admin", http.StatusFound)
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	ip := extractClientIP(r)
	now := time.Now()
	if !s.loginLim.allow(ip, now) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many failed login attempts. Try again in 5 minutes."})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}

	if !s.cfg.VerifyAdminCredentials(req.Username, req.Password) {
		s.loginLim.record(ip, false, now)
		s.log.Warn("Admin login failed", zap.String("ip", ip), zap.String("username", req.Username))
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid username or password"})
		return
	}

	s.loginLim.record(ip, true, now)
	tok, err := s.signer.SignAdminSession("admin:"+strings.TrimSpace(req.Username), adminSessionTTL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Session signing failed"})
		return
	}
	s.setAdminCookie(w, r, tok, int(adminSessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	s.setAdminCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminCookieName)
		if err != nil || c.Value == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		if _, err := s.signer.VerifyAdminSession(c.Value); err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "session expired"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

func (s *Server) setAdminCookie(w http.ResponseWriter, r *http.Request, val string, maxAge int) {
	isHTTPS := r.TLS != nil ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") ||
		strings.HasPrefix(s.cfg.GetBaseURL(), "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    val,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	s.ipMu.Lock()
	type ipCount struct {
		IP    string `json:"ip"`
		Count int    `json:"count"`
	}
	activeIPs := make([]ipCount, 0, len(s.ipStreams))
	for ip, cnt := range s.ipStreams {
		if cnt > 0 {
			activeIPs = append(activeIPs, ipCount{IP: ip, Count: cnt})
		}
	}
	s.ipMu.Unlock()
	sort.Slice(activeIPs, func(i, j int) bool { return activeIPs[i].Count > activeIPs[j].Count })

	var workers []tginternal.WorkerSnapshot
	if s.adminPool != nil {
		workers = s.adminPool.Snapshots()
	}

	var bwSeries []state.BandwidthPoint
	var liveBPS float64
	if s.state != nil && s.state.Bandwidth != nil {
		bwSeries, liveBPS = s.state.Bandwidth.Series(60)
	}

	var entries, capMB int
	var hits, misses int64
	if s.cacheCtrl != nil {
		entries, capMB, hits, misses = s.cacheCtrl.CacheStats()
	}

	var remoteNodes []state.RemoteNodeStatus
	if s.nodes != nil {
		remoteNodes = s.nodes.Statuses()
	} else {
		remoteNodes = []state.RemoteNodeStatus{}
	}

	var kaSnap state.KeepAliveSnapshot
	if s.keepAlive != nil {
		kaSnap = s.keepAlive.Snapshot()
	} else {
		kaEnabled, kaInterval, _, _ := s.cfg.GetKeepAliveConfig()
		kaSnap = state.KeepAliveSnapshot{
			Enabled:     kaEnabled,
			IntervalSec: kaInterval,
			Targets:     s.cfg.GetKeepAliveTargets(),
			Statuses:    []state.KeepAliveStatus{},
		}
	}

	dbConnected := false
	if s.state != nil && s.state.HasDatabase() {
		dbConnected = s.state.DatabaseHealthy(r.Context())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ready":                  s.isReady(),
		"uptime_sec":             int64(time.Since(s.startedAt).Seconds()),
		"brand_name":             s.cfg.GetBrandName(),
		"bot_mode":               map[bool]string{true: "worker", false: "full"}[s.cfg.IsWorkerMode()],
		"worker_routing_mode":    s.cfg.GetWorkerRoutingMode(),
		"maintenance_mode":       s.cfg.IsMaintenanceMode(),
		"max_concurrent_streams": s.cfg.GetMaxConcurrentStreams(),
		"max_streams_per_ip":     s.cfg.GetMaxStreamsPerIP(),
		"database": map[string]any{
			"configured": s.cfg.DatabaseURL != "",
			"connected":  dbConnected,
			"mode":       s.cfg.GetBootSummary().DatabaseMode,
		},
		"stats": map[string]any{
			"active_streams": s.activeStreams.Load(),
			"bytes_served":   s.bytesServed.Load(),
			"total_requests": s.totalRequests.Load(),
		},
		"live_bps":         liveBPS,
		"bandwidth_series": bwSeries,
		"workers":          workers,
		"remote_workers":   remoteNodes,
		"keepalive":        kaSnap,
		"active_ips":       activeIPs,
		"cache": map[string]any{
			"entries":     entries,
			"capacity_mb": capMB,
			"hits":        hits,
			"misses":      misses,
		},
		"runtime": map[string]any{
			"heap_alloc": ms.HeapAlloc,
			"sys":        ms.Sys,
			"goroutines": runtime.NumGoroutine(),
			"num_cpu":    runtime.NumCPU(),
			"gomaxprocs": runtime.GOMAXPROCS(0),
		},
	})
}

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime":    s.cfg.SnapshotRuntime(),
		"boot":       s.cfg.GetBootSummary(),
		"env_export": s.cfg.RenderEnvExport(),
	})
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var patch config.RuntimePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON payload"})
		return
	}

	updated, err := s.cfg.ApplyRuntimePatch(patch)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.syncRuntimeDeps(updated, true)
	s.log.Info("Runtime settings updated via Admin Panel",
		zap.Int("prefetch", updated.StreamPrefetchChunks),
		zap.Bool("maintenance", updated.MaintenanceMode),
		zap.Bool("keepalive", updated.KeepAliveEnabled),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime":    updated,
		"boot":       s.cfg.GetBootSummary(),
		"env_export": s.cfg.RenderEnvExport(),
	})
}

func (s *Server) handleAdminResetSettings(w http.ResponseWriter, _ *http.Request) {
	updated, err := s.cfg.ResetToEnvDefaults()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.syncRuntimeDeps(updated, false)
	s.log.Info("Runtime settings reset to env defaults via Admin Panel")
	writeJSON(w, http.StatusOK, map[string]any{
		"runtime":    updated,
		"boot":       s.cfg.GetBootSummary(),
		"env_export": s.cfg.RenderEnvExport(),
	})
}

func (s *Server) handleAdminPingWorkers(w http.ResponseWriter, r *http.Request) {
	if s.adminPool == nil {
		writeJSON(w, http.StatusOK, map[string]any{"results": []any{}})
		return
	}
	res := s.adminPool.PingWorkers(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) syncRuntimeDeps(updated config.RuntimeSettings, immediate bool) {
	if s.cacheCtrl != nil {
		s.cacheCtrl.ResizeCache(updated.ChunkCacheMB)
	}
	if s.nodes != nil {
		s.nodes.SetNodes(updated.WorkerNodes)
		if immediate {
			go func() {
				pCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
				defer cancel()
				s.nodes.ProbeAll(pCtx)
			}()
		}
	}
	if immediate && updated.TMDBAPIKey != "" && s.catalog != nil {
		if wake, ok := s.catalog.(interface{ TriggerTMDBEnricher() }); ok {
			wake.TriggerTMDBEnricher()
		}
	}
	if s.keepAlive != nil {
		s.keepAlive.Configure(updated.KeepAliveEnabled, updated.KeepAliveIntervalSec, s.cfg.GetKeepAliveTargets())
		if immediate && updated.KeepAliveEnabled {
			go func() {
				kCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				s.keepAlive.PingNow(kCtx)
			}()
		}
	}
}

func (s *Server) handleAdminProbeRemoteWorkers(w http.ResponseWriter, r *http.Request) {
	if s.nodes == nil {
		writeJSON(w, http.StatusOK, map[string]any{"remote_workers": []any{}})
		return
	}
	res := s.nodes.ProbeAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"remote_workers": res})
}

func (s *Server) handleAdminPingKeepAlive(w http.ResponseWriter, r *http.Request) {
	if s.keepAlive == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"keepalive": state.KeepAliveSnapshot{Statuses: []state.KeepAliveStatus{}},
		})
		return
	}
	enabled, intervalSec, _, _ := s.cfg.GetKeepAliveConfig()
	s.keepAlive.Configure(enabled, intervalSec, s.cfg.GetKeepAliveTargets())
	s.keepAlive.PingNow(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"keepalive": s.keepAlive.Snapshot()})
}

func (s *Server) handleAdminRemoteWorkerSSO(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimRight(strings.TrimSpace(r.URL.Query().Get("url")), "/")
	if target == "" {
		http.Error(w, "Missing url parameter", http.StatusBadRequest)
		return
	}
	allowed := false
	for _, configured := range s.cfg.GetWorkerNodes() {
		if strings.EqualFold(configured, target) {
			allowed = true
			break
		}
	}
	if !allowed {
		http.Error(w, "Target URL is not in configured WORKER_NODES", http.StatusForbidden)
		return
	}

	tok, err := s.signer.SignAdminSession("owner:panel", 5*time.Minute)
	if err != nil {
		http.Error(w, "Failed to sign SSO token", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, target+"/admin/sso?token="+url.QueryEscape(tok), http.StatusFound)
}

func (s *Server) handleAdminClearCooldown(w http.ResponseWriter, r *http.Request) {
	if s.adminPool == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "pool unavailable"})
		return
	}
	id := r.PathValue("id")
	if !s.adminPool.ClearWorkerCooldown(id) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "worker not found"})
		return
	}
	s.log.Info("Worker cooldown cleared via Admin Panel", zap.String("worker", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListFiles(w http.ResponseWriter, _ *http.Request) {
	var files []state.RecentFile
	if s.state != nil {
		files = s.state.ListFiles()
	}
	if files == nil {
		files = []state.RecentFile{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleAdminDeleteFile(w http.ResponseWriter, r *http.Request) {
	msgID, err := strconv.Atoi(r.PathValue("msgID"))
	if err != nil || msgID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid msgID"})
		return
	}
	if s.state != nil && s.state.DeleteFile(msgID) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "file not found"})
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) {
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	var entries []state.LogEntry
	if s.state != nil && s.state.Logs != nil {
		entries = s.state.Logs.Entries(level, 250)
	}
	if entries == nil {
		entries = []state.LogEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleAdminCatalogSync(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog indexing requires full mode with PostgreSQL"})
		return
	}
	full := r.URL.Query().Get("full") != "0"
	sum, err := s.catalog.SyncChannelHistory(r.Context(), full)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "summary": sum})
}

func (s *Server) handleAdminListCatalogSources(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sources": []any{}, "tmdb_pending": 0})
		return
	}
	sources, pending, err := s.catalog.ListSourceChannels(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources, "tmdb_pending": pending})
}

func (s *Server) handleAdminAddCatalogSource(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog indexing requires full mode with PostgreSQL"})
		return
	}
	var req struct {
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	if strings.TrimSpace(req.Channel) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "channel ID or @username is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	src, err := s.catalog.AddSourceChannel(ctx, req.Channel)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "source": src})
}

func (s *Server) handleAdminSyncCatalogSource(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source id"})
		return
	}
	if err := s.catalog.StartSourceSync(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminPauseCatalogSource(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source id"})
		return
	}
	if err := s.catalog.PauseSourceSync(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteCatalogSource(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source id"})
		return
	}
	if err := s.catalog.RemoveSourceChannel(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListAppUsers(w http.ResponseWriter, r *http.Request) {
	if s.appDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"users": []any{}})
		return
	}
	users, err := s.appDB.ListAppUsers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if users == nil {
		users = []db.AppUserRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminToggleAppUser(w http.ResponseWriter, r *http.Request) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "PostgreSQL required"})
		return
	}
	uname := strings.TrimSpace(r.PathValue("username"))
	var req struct {
		Disabled bool `json:"disabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	updated, err := s.appDB.SetAppUserDisabled(r.Context(), uname, req.Disabled)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !updated {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "user not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil && !errors.Is(err, context.Canceled) {
		return
	}
}
