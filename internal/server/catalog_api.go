package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/catalog"
	"tg-dirl/internal/config"
	"tg-dirl/internal/db"
	tginternal "tg-dirl/internal/tg"
)

var reValidAppUsername = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,32}$`)

// AppUserDatabase stores isolated watch-only AuroraPlay user accounts (no Admin access).
type AppUserDatabase interface {
	RegisterAppUser(ctx context.Context, username, displayName, passwordHash string) (string, error)
	AuthenticateAppUser(ctx context.Context, username, password string, verifyHashFn func(pw, encoded string) bool) (string, string, bool, error)
	ListAppUsers(ctx context.Context) ([]db.AppUserRecord, error)
	SetAppUserDisabled(ctx context.Context, username string, disabled bool) (bool, error)
	EnsureDefaultProfile(ctx context.Context, ownerUserKey, defaultName string) ([]db.UserProfile, error)
	ListProfiles(ctx context.Context, ownerUserKey string) ([]db.UserProfile, error)
	ResolveEffectiveUserKey(ctx context.Context, ownerUserKey string, profileID int64) (string, bool, error)
	CreateProfile(ctx context.Context, ownerUserKey, name, avatarID, pinHash string, isKids bool) (db.UserProfile, error)
	UpdateProfile(ctx context.Context, ownerUserKey string, profileID int64, name, avatarID, pinHash *string, clearPIN bool, isKids *bool) (db.UserProfile, error)
	DeleteProfile(ctx context.Context, ownerUserKey string, profileID int64) error
	VerifyProfilePIN(ctx context.Context, ownerUserKey string, profileID int64, pin string, verifyFn func(pw, encoded string) bool) (bool, error)
	SetAppUserPassword(ctx context.Context, ownerUserKey, newHash string) error
	SetWatchlist(ctx context.Context, userKey string, titleID int64, add bool) error
	DeleteWatchProgress(ctx context.Context, userKey string, titleID int64) error
}

// AttachAppDB attaches persistent watch-only app user storage onto Server.
func (s *Server) AttachAppDB(appDB AppUserDatabase) {
	s.appDB = appDB
}

// CatalogProvider exposes AuroraPlay catalog browse, artwork, progress sync, and channel backfill.
type CatalogProvider interface {
	Home(ctx context.Context, userKey string) (*db.CatalogHomeData, error)
	HomeScoped(ctx context.Context, userKey string, kidsOnly bool) (*db.CatalogHomeData, error)
	Search(ctx context.Context, q, mediaType, genre, userKey string, limit, offset int) ([]db.CatalogTitle, int, error)
	Detail(ctx context.Context, titleID int64, userKey string) (*db.CatalogTitleDetail, error)
	DetailWithExtras(ctx context.Context, titleID int64, userKey string) (*catalog.TitleExtras, error)
	SaveProgress(ctx context.Context, userKey string, titleID int64, msgID int, positionMs, durationMs int64) error
	GetThumbBytes(ctx context.Context, msgID int) (posterURL string, data []byte, err error)
	GetThumbBytesInChannel(ctx context.Context, channelID int64, msgID int) (posterURL string, data []byte, err error)
	SyncChannelHistory(ctx context.Context, fullRescan bool) (catalog.SyncSummary, error)
	AddSourceChannel(ctx context.Context, rawRef string) (db.CatalogSource, error)
	ListSourceChannels(ctx context.Context) ([]db.CatalogSource, int64, error)
	RemoveSourceChannel(ctx context.Context, sourceID int64) error
	StartSourceSync(sourceID int64) error
	PauseSourceSync(sourceID int64) error
}

type appAuthContext struct {
	OwnerKey  string
	UserKey   string
	RawToken  string
	ProfileID int64
	KidsOnly  bool
}

// AttachCatalog wires the automated catalog & thumbnail provider onto Server.
func (s *Server) AttachCatalog(c CatalogProvider) {
	s.catalog = c
}

type catalogTitleDTO struct {
	ID               int64   `json:"id"`
	CanonicalKey     string  `json:"canonical_key"`
	MediaType        string  `json:"media_type"`
	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title,omitempty"`
	Year             int     `json:"year"`
	Overview         string  `json:"overview"`
	Rating           float64 `json:"rating"`
	Genres           string  `json:"genres"`
	TMDBID           int64   `json:"tmdb_id"`
	PosterURL        string  `json:"poster_url,omitempty"`
	BackdropURL      string  `json:"backdrop_url,omitempty"`
	ThumbURL         string  `json:"thumb_url,omitempty"`
	ThumbMsgID       int     `json:"thumb_msg_id"`
	RuntimeSec       int     `json:"runtime_sec"`
	FileCount        int     `json:"file_count"`
	EpisodeCount     int     `json:"episode_count"`
	BestChannelID    int64   `json:"best_channel_id,omitempty"`
	BestMsgID        int     `json:"best_msg_id"`
	BestFileName     string  `json:"best_file_name"`
	BestQualityLabel string  `json:"best_quality_label"`
	BestSize         int64   `json:"best_size"`
	BestStreamURL    string  `json:"best_stream_url,omitempty"`
	BestDownloadURL  string  `json:"best_download_url,omitempty"`
	ResumeMsgID      int     `json:"resume_msg_id"`
	ResumePositionMs int64   `json:"resume_position_ms"`
	ResumeDurationMs int64   `json:"resume_duration_ms"`
	InMyList         bool    `json:"in_my_list"`
}

type catalogFileDTO struct {
	ChannelID    int64     `json:"channel_id,omitempty"`
	MsgID        int       `json:"msg_id"`
	TitleID      int64     `json:"title_id"`
	FileName     string    `json:"file_name"`
	Size         int64     `json:"size"`
	MimeType     string    `json:"mime_type"`
	DurationSec  int       `json:"duration_sec"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	Resolution   string    `json:"resolution"`
	QualityLabel string    `json:"quality_label"`
	QualityScore int       `json:"quality_score"`
	Season       int       `json:"season"`
	Episode      int       `json:"episode"`
	StreamURL    string    `json:"stream_url"`
	DownloadURL  string    `json:"download_url"`
	WatchURL     string    `json:"watch_url"`
	ThumbURL     string    `json:"thumb_url,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type catalogHomeDTO struct {
	BrandName        string            `json:"brand_name"`
	ClusterWorkers   int               `json:"cluster_workers"`
	ClusterNodes     []string          `json:"cluster_nodes,omitempty"`
	MirrorURLs       []string          `json:"mirror_urls,omitempty"`
	StreamTier1URLs  []string          `json:"stream_tier1_urls,omitempty"`
	StreamOverflow   []string          `json:"stream_overflow_urls,omitempty"`
	Featured         *catalogTitleDTO  `json:"featured,omitempty"`
	ContinueWatching []catalogTitleDTO `json:"continue_watching"`
	MyList           []catalogTitleDTO `json:"my_list"`
	RecentlyAdded    []catalogTitleDTO `json:"recently_added"`
	Movies           []catalogTitleDTO `json:"movies"`
	Series           []catalogTitleDTO `json:"series"`
	Genres           []string          `json:"genres"`
}

type catalogSubtitleDTO struct {
	ChannelID int64  `json:"channel_id,omitempty"`
	MsgID     int    `json:"msg_id"`
	Language  string `json:"language"`
	FileName  string `json:"file_name"`
	Season    int    `json:"season"`
	Episode   int    `json:"episode"`
	StreamURL string `json:"stream_url"`
}

type catalogEpisodeGroupDTO struct {
	Season           int              `json:"season"`
	Episode          int              `json:"episode"`
	Name             string           `json:"name"`
	Overview         string           `json:"overview,omitempty"`
	AirDate          string           `json:"air_date,omitempty"`
	StillURL         string           `json:"still_url,omitempty"`
	RuntimeSec       int              `json:"runtime_sec"`
	ResumePositionMs int64            `json:"resume_position_ms"`
	ResumeDurationMs int64            `json:"resume_duration_ms"`
	Completed        bool             `json:"completed"`
	BestFile         *catalogFileDTO  `json:"best_file,omitempty"`
	Editions         []catalogFileDTO `json:"editions"`
}

type catalogSeasonDTO struct {
	Season   int                      `json:"season"`
	Episodes []catalogEpisodeGroupDTO `json:"episodes"`
}

func (s *Server) handleAppInfo(w http.ResponseWriter, r *http.Request) {
	rel, available, _ := s.inspectAPKAvailability()
	var apkDownloadURL string
	if available {
		apkDownloadURL = s.requestBaseURL(r) + "/download/auroraplay.apk"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"brand_name":       s.cfg.GetBrandName(),
		"signup_enabled":   s.cfg.IsAppSignupEnabled() && s.appDB != nil,
		"app_version":      rel.Version,
		"apk_download_url": apkDownloadURL,
		"apk_size":         rel.Size,
		"apk_sha256":       rel.SHA256,
		"release_notes":    rel.ReleaseNotes,
	})
}

func (s *Server) handleAppRegister(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.IsAppSignupEnabled() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "App self-registration is disabled by administrator"})
		return
	}
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Account registration requires PostgreSQL enabled"})
		return
	}
	ip := extractClientIP(r)
	now := time.Now()
	if !s.loginLim.allow(ip, now) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many attempts. Try again in 5 minutes."})
		return
	}

	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}

	username := strings.ToLower(strings.TrimSpace(req.Username))
	if !reValidAppUsername.MatchString(username) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Username must be 3-32 characters (letters, numbers, ., _, -)"})
		return
	}
	if strings.EqualFold(username, s.cfg.AdminUser) || username == "admin" || username == "root" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "That username is reserved"})
		return
	}
	pw := strings.TrimSpace(req.Password)
	if len(pw) < 4 || len(pw) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password must be at least 4 characters"})
		return
	}

	hash, err := config.HashPassword(pw)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Password hashing failed"})
		return
	}
	userKey, err := s.appDB.RegisterAppUser(r.Context(), username, req.DisplayName, hash)
	if err != nil {
		if errors.Is(err, db.ErrAppUserExists) {
			s.loginLim.record(ip, false, now)
			writeJSON(w, http.StatusConflict, map[string]any{"error": "Username is already taken"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	tok, err := s.signer.SignAppSession(userKey, 30*24*time.Hour)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Session signing failed"})
		return
	}
	display := strings.TrimSpace(req.DisplayName)
	if display == "" {
		display = username
	}
	s.log.Info("Registered new watch-only app user", zap.String("user", userKey), zap.String("ip", ip))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"token":        tok,
		"user":         userKey,
		"display_name": display,
		"role":         "viewer",
		"brand_name":   s.cfg.GetBrandName(),
	})
}

func (s *Server) handleAppLogin(w http.ResponseWriter, r *http.Request) {
	ip := extractClientIP(r)
	now := time.Now()
	if !s.loginLim.allow(ip, now) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many failed login attempts. Try again in 5 minutes."})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Passcode string `json:"passcode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	secret := req.Password
	if secret == "" {
		secret = req.Passcode
	}

	userKey := ""
	displayName := ""
	role := "viewer"

	// 1. Check self-registered watch-only user accounts first when username is provided.
	if s.appDB != nil && strings.TrimSpace(req.Username) != "" {
		uk, dName, found, authErr := s.appDB.AuthenticateAppUser(r.Context(), req.Username, secret, config.VerifyPasswordHash)
		if found {
			if errors.Is(authErr, db.ErrAppUserDisabled) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "This viewer account is disabled"})
				return
			}
			if authErr != nil {
				s.loginLim.record(ip, false, now)
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid username or password"})
				return
			}
			userKey = uk
			displayName = dName
		}
	}

	// 2. Fallback to optional APP_ACCESS_KEY or Admin credentials if not an app-registered viewer account.
	if userKey == "" {
		uk, ok := s.cfg.VerifyAppAccess(req.Username, secret)
		if !ok {
			s.loginLim.record(ip, false, now)
			s.log.Warn("App login failed", zap.String("ip", ip), zap.String("username", req.Username))
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid credentials or access key"})
			return
		}
		userKey = uk
		displayName = strings.TrimSpace(req.Username)
		if displayName == "" {
			displayName = "Owner"
		}
	}

	s.loginLim.record(ip, true, now)
	tok, err := s.signer.SignAppSession(userKey, 30*24*time.Hour)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Session signing failed"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"token":        tok,
		"user":         userKey,
		"display_name": displayName,
		"role":         role,
		"brand_name":   s.cfg.GetBrandName(),
	})
}

func (s *Server) requireApp(next func(w http.ResponseWriter, r *http.Request, auth appAuthContext)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := ""
		if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); len(authHdr) > 7 && strings.EqualFold(authHdr[:7], "Bearer ") {
			tok = strings.TrimSpace(authHdr[7:])
		}
		if tok == "" {
			tok = strings.TrimSpace(r.URL.Query().Get("token"))
		}

		ownerKey := ""
		if tok != "" {
			if sub, err := s.signer.VerifyAppSession(tok); err == nil {
				ownerKey = sub
			} else if sub, err := s.signer.VerifyAdminSession(tok); err == nil {
				ownerKey = sub
			}
		}
		if ownerKey == "" {
			if c, cErr := r.Cookie(adminCookieName); cErr == nil && c.Value != "" {
				if sub, err := s.signer.VerifyAdminSession(c.Value); err == nil {
					ownerKey = sub
					tok = c.Value
				}
			}
		}
		if ownerKey == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}

		effKey := ownerKey
		kidsOnly := false
		var profileID int64
		if rawPID := strings.TrimSpace(r.Header.Get("X-Profile-Id")); rawPID != "" {
			if pid, pErr := strconv.ParseInt(rawPID, 10, 64); pErr == nil && pid > 0 {
				profileID = pid
			}
		} else if rawPID := strings.TrimSpace(r.URL.Query().Get("profile_id")); rawPID != "" {
			if pid, pErr := strconv.ParseInt(rawPID, 10, 64); pErr == nil && pid > 0 {
				profileID = pid
			}
		}
		if profileID > 0 && s.appDB != nil {
			if resolved, kids, rErr := s.appDB.ResolveEffectiveUserKey(r.Context(), ownerKey, profileID); rErr == nil && resolved != "" {
				effKey = resolved
				kidsOnly = kids
			}
		}

		w.Header().Set("Cache-Control", "no-store")
		next(w, r, appAuthContext{
			OwnerKey:  ownerKey,
			UserKey:   effKey,
			RawToken:  tok,
			ProfileID: profileID,
			KidsOnly:  kidsOnly,
		})
	}
}

func (s *Server) handleAppHome(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog requires full mode with PostgreSQL enabled"})
		return
	}
	data, err := s.catalog.HomeScoped(r.Context(), auth.UserKey, auth.KidsOnly)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	baseURL := s.requestBaseURL(r)
	var mirrorURLs, tier1URLs, tier2URLs []string
	if s.nodes != nil {
		tier1URLs, tier2URLs = s.nodes.AppStreamMirrorTiers(s.cfg.GetStreamOverflowPct())
		mirrorURLs = make([]string, 0, len(tier1URLs)+len(tier2URLs))
		mirrorURLs = append(mirrorURLs, tier1URLs...)
		mirrorURLs = append(mirrorURLs, tier2URLs...)
	}
	resp := catalogHomeDTO{
		BrandName:        s.cfg.GetBrandName(),
		ClusterWorkers:   s.totalClusterBots(),
		ClusterNodes:     s.healthyClusterHostLabels(),
		MirrorURLs:       mirrorURLs,
		StreamTier1URLs:  tier1URLs,
		StreamOverflow:   tier2URLs,
		ContinueWatching: s.toTitleDTOs(baseURL, auth.RawToken, data.ContinueWatching),
		MyList:           s.toTitleDTOs(baseURL, auth.RawToken, data.MyList),
		RecentlyAdded:    s.toTitleDTOs(baseURL, auth.RawToken, data.RecentlyAdded),
		Movies:           s.toTitleDTOs(baseURL, auth.RawToken, data.Movies),
		Series:           s.toTitleDTOs(baseURL, auth.RawToken, data.Series),
		Genres:           data.Genres,
	}
	if data.Featured != nil {
		f := s.toTitleDTO(baseURL, auth.RawToken, *data.Featured)
		resp.Featured = &f
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAppCatalog(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	q := r.URL.Query().Get("q")
	mediaType := r.URL.Query().Get("type")
	genre := r.URL.Query().Get("genre")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	items, total, err := s.catalog.Search(r.Context(), q, mediaType, genre, auth.UserKey, limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if auth.KidsOnly {
		filtered := make([]db.CatalogTitle, 0, len(items))
		for _, item := range items {
			gl := strings.ToLower(item.Genres)
			if strings.Contains(gl, "animation") || strings.Contains(gl, "family") || strings.Contains(gl, "kids") || strings.Contains(gl, "adventure") {
				filtered = append(filtered, item)
			}
		}
		items = filtered
		total = len(filtered)
	}
	baseURL := s.requestBaseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.toTitleDTOs(baseURL, auth.RawToken, items),
		"total": total,
	})
}

func (s *Server) handleAppTitleDetail(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid title id"})
		return
	}
	extras, err := s.catalog.DetailWithExtras(r.Context(), id, auth.UserKey)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if extras == nil || extras.Detail == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "title not found"})
		return
	}
	detail := extras.Detail

	baseURL := s.requestBaseURL(r)
	ttl := s.cfg.GetLinkTTL()
	filesDTO := make([]catalogFileDTO, 0, len(detail.Files))
	for _, f := range detail.Files {
		tok, sErr := s.signMsgToken(f.ChannelID, f.MsgID, ttl)
		if sErr != nil {
			continue
		}
		escaped := url.PathEscape(f.FileName)
		var thumbURL string
		if f.HasTGThumb {
			thumbURL = s.buildThumbURLInChannel(baseURL, f.ChannelID, f.MsgID, auth.RawToken)
		}
		filesDTO = append(filesDTO, catalogFileDTO{
			ChannelID:    f.ChannelID,
			MsgID:        f.MsgID,
			TitleID:      f.TitleID,
			FileName:     f.FileName,
			Size:         f.Size,
			MimeType:     f.MimeType,
			DurationSec:  f.DurationSec,
			Width:        f.Width,
			Height:       f.Height,
			Resolution:   f.Resolution,
			QualityLabel: f.QualityLabel,
			QualityScore: f.QualityScore,
			Season:       f.Season,
			Episode:      f.Episode,
			StreamURL:    fmt.Sprintf("%s/stream/%s/%s", baseURL, tok, escaped),
			DownloadURL:  fmt.Sprintf("%s/dl/%s/%s", baseURL, tok, escaped),
			WatchURL:     fmt.Sprintf("%s/watch/%s/%s", baseURL, tok, escaped),
			ThumbURL:     thumbURL,
			CreatedAt:    f.CreatedAt,
		})
	}

	subtitlesDTO := make([]catalogSubtitleDTO, 0, len(detail.Subtitles))
	for _, sub := range detail.Subtitles {
		tok, sErr := s.signMsgToken(sub.ChannelID, sub.MsgID, ttl)
		if sErr != nil {
			continue
		}
		escaped := url.PathEscape(sub.FileName)
		subtitlesDTO = append(subtitlesDTO, catalogSubtitleDTO{
			ChannelID: sub.ChannelID,
			MsgID:     sub.MsgID,
			Language:  sub.Language,
			FileName:  sub.FileName,
			Season:    sub.Season,
			Episode:   sub.Episode,
			StreamURL: fmt.Sprintf("%s/stream/%s/%s", baseURL, tok, escaped),
		})
	}

	seasonsDTO := buildEpisodeSeasons(filesDTO, detail.Episodes, detail.EpisodeProgress)

	// Asynchronously pre-warm Telegram FileMeta for the top playable files while user reads detail view.
	if warmer, ok := s.metaLookup.(interface {
		WarmInChannel(context.Context, int64, int)
	}); ok && len(detail.Files) > 0 {
		limit := 2
		if len(detail.Files) < limit {
			limit = len(detail.Files)
		}
		targets := append([]db.CatalogFile(nil), detail.Files[:limit]...)
		go func() {
			wCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			for _, f := range targets {
				if wCtx.Err() != nil {
					break
				}
				warmer.WarmInChannel(wCtx, f.ChannelID, f.MsgID)
			}
		}()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"title":          s.toTitleDTO(baseURL, auth.RawToken, detail.Title),
		"files":          filesDTO,
		"seasons":        seasonsDTO,
		"subtitles":      subtitlesDTO,
		"cast":           extras.Cast,
		"trailer_url":    extras.TrailerURL,
		"similar_titles": s.toTitleDTOs(baseURL, auth.RawToken, extras.SimilarTitles),
		"progress":       detail.Progress,
	})
}

func (s *Server) handleAppThumb(w http.ResponseWriter, r *http.Request, _ appAuthContext) {
	if s.catalog == nil {
		http.NotFound(w, r)
		return
	}
	msgID, err := strconv.Atoi(r.PathValue("msgID"))
	if err != nil || msgID <= 0 {
		http.NotFound(w, r)
		return
	}

	chID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("ch")), 10, 64)
	if chID < 0 {
		chID = 0
	}

	posterURL, data, err := s.catalog.GetThumbBytesInChannel(r.Context(), chID, msgID)
	if err == nil && len(data) > 0 {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	if posterURL != "" {
		http.Redirect(w, r, posterURL, http.StatusFound)
		return
	}
	if err == nil || tginternal.ErrMessageNotFound == err {
		http.NotFound(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleAppProgress(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	var req struct {
		TitleID    int64 `json:"title_id"`
		MsgID      int   `json:"msg_id"`
		PositionMs int64 `json:"position_ms"`
		DurationMs int64 `json:"duration_ms"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	if req.TitleID <= 0 || req.MsgID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "title_id and msg_id are required"})
		return
	}
	if err := s.catalog.SaveProgress(r.Context(), auth.UserKey, req.TitleID, req.MsgID, req.PositionMs, req.DurationMs); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppDeleteProgress(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Database unavailable"})
		return
	}
	titleID, err := strconv.ParseInt(r.PathValue("titleId"), 10, 64)
	if err != nil || titleID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid title_id"})
		return
	}
	if err := s.appDB.DeleteWatchProgress(r.Context(), auth.UserKey, titleID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppSetWatchlist(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Database unavailable"})
		return
	}
	titleID, err := strconv.ParseInt(r.PathValue("titleId"), 10, 64)
	if err != nil || titleID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid title_id"})
		return
	}
	add := r.Method == http.MethodPost
	if err := s.appDB.SetWatchlist(r.Context(), auth.UserKey, titleID, add); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "in_my_list": add})
}

func (s *Server) handleAppListProfiles(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"profiles": []db.UserProfile{{
				ID:           1,
				OwnerUserKey: auth.OwnerKey,
				Name:         "Main",
				AvatarID:     "gold_crown",
				IsDefault:    true,
			}},
			"can_change_password": strings.HasPrefix(auth.OwnerKey, "user:"),
		})
		return
	}
	profiles, err := s.appDB.EnsureDefaultProfile(r.Context(), auth.OwnerKey, "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":            profiles,
		"can_change_password": strings.HasPrefix(auth.OwnerKey, "user:"),
	})
}

func (s *Server) handleAppCreateProfile(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Profiles require PostgreSQL"})
		return
	}
	var req struct {
		Name     string `json:"name"`
		AvatarID string `json:"avatar_id"`
		PIN      string `json:"pin"`
		IsKids   bool   `json:"is_kids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	pin := strings.TrimSpace(req.PIN)
	pinHash := ""
	if pin != "" {
		if len(pin) != 4 || !isDigitsOnly(pin) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "PIN must be 4 digits"})
			return
		}
		h, err := config.HashPassword(pin)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "PIN hashing failed"})
			return
		}
		pinHash = h
	}
	p, err := s.appDB.CreateProfile(r.Context(), auth.OwnerKey, req.Name, req.AvatarID, pinHash, req.IsKids)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": p})
}

func (s *Server) handleAppUpdateProfile(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Profiles require PostgreSQL"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid profile id"})
		return
	}
	var req struct {
		Name     *string `json:"name"`
		AvatarID *string `json:"avatar_id"`
		PIN      *string `json:"pin"`
		ClearPIN bool    `json:"clear_pin"`
		IsKids   *bool   `json:"is_kids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	var pinHashPtr *string
	if req.PIN != nil {
		pin := strings.TrimSpace(*req.PIN)
		if pin == "" {
			req.ClearPIN = true
		} else {
			if len(pin) != 4 || !isDigitsOnly(pin) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "PIN must be 4 digits"})
				return
			}
			h, hErr := config.HashPassword(pin)
			if hErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "PIN hashing failed"})
				return
			}
			pinHashPtr = &h
		}
	}
	p, err := s.appDB.UpdateProfile(r.Context(), auth.OwnerKey, id, req.Name, req.AvatarID, pinHashPtr, req.ClearPIN, req.IsKids)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": p})
}

func (s *Server) handleAppDeleteProfile(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Profiles require PostgreSQL"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid profile id"})
		return
	}
	if err := s.appDB.DeleteProfile(r.Context(), auth.OwnerKey, id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppVerifyProfilePIN(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid profile id"})
		return
	}
	var req struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	ok, err := s.appDB.VerifyProfilePIN(r.Context(), auth.OwnerKey, id, strings.TrimSpace(req.PIN), config.VerifyPasswordHash)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Incorrect profile PIN"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppChangePassword(w http.ResponseWriter, r *http.Request, auth appAuthContext) {
	if s.appDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Account database unavailable"})
		return
	}
	if !strings.HasPrefix(auth.OwnerKey, "user:") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password change is only available for registered viewer accounts"})
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid JSON body"})
		return
	}
	cur := strings.TrimSpace(req.CurrentPassword)
	nextPW := strings.TrimSpace(req.NewPassword)
	if len(nextPW) < 4 || len(nextPW) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "New password must be 4-128 characters"})
		return
	}
	uname := strings.TrimPrefix(auth.OwnerKey, "user:")
	_, _, found, authErr := s.appDB.AuthenticateAppUser(r.Context(), uname, cur, config.VerifyPasswordHash)
	if !found || authErr != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Current password is incorrect"})
		return
	}
	hash, err := config.HashPassword(nextPW)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Password hashing failed"})
		return
	}
	if err := s.appDB.SetAppUserPassword(r.Context(), auth.OwnerKey, hash); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppSync(w http.ResponseWriter, r *http.Request, _ appAuthContext) {
	if s.catalog == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Catalog unavailable"})
		return
	}
	full := r.URL.Query().Get("full") == "1"
	sum, err := s.catalog.SyncChannelHistory(r.Context(), full)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "summary": sum})
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func buildEpisodeSeasons(files []catalogFileDTO, metaList []db.CatalogEpisode, progList []db.EpisodeProgress) []catalogSeasonDTO {
	type seKey struct {
		season  int
		episode int
	}
	metaMap := make(map[seKey]db.CatalogEpisode, len(metaList))
	for _, m := range metaList {
		metaMap[seKey{m.Season, m.Episode}] = m
	}
	progMap := make(map[seKey]db.EpisodeProgress, len(progList))
	for _, p := range progList {
		progMap[seKey{p.Season, p.Episode}] = p
	}
	grouped := make(map[int]map[int][]catalogFileDTO)
	for _, f := range files {
		if f.Season <= 0 || f.Episode <= 0 {
			continue
		}
		if grouped[f.Season] == nil {
			grouped[f.Season] = make(map[int][]catalogFileDTO)
		}
		grouped[f.Season][f.Episode] = append(grouped[f.Season][f.Episode], f)
	}
	if len(grouped) == 0 {
		return []catalogSeasonDTO{}
	}

	seasonNums := make([]int, 0, len(grouped))
	for sn := range grouped {
		seasonNums = append(seasonNums, sn)
	}
	sort.Ints(seasonNums)

	out := make([]catalogSeasonDTO, 0, len(seasonNums))
	for _, sn := range seasonNums {
		epMap := grouped[sn]
		epNums := make([]int, 0, len(epMap))
		for en := range epMap {
			epNums = append(epNums, en)
		}
		sort.Ints(epNums)

		eps := make([]catalogEpisodeGroupDTO, 0, len(epNums))
		for _, en := range epNums {
			editions := epMap[en]
			sort.SliceStable(editions, func(i, j int) bool {
				if editions[i].QualityScore != editions[j].QualityScore {
					return editions[i].QualityScore > editions[j].QualityScore
				}
				return editions[i].Size > editions[j].Size
			})
			best := editions[0]
			key := seKey{sn, en}
			epMeta := metaMap[key]
			epProg := progMap[key]

			epName := strings.TrimSpace(epMeta.Name)
			if epName == "" {
				epName = fmt.Sprintf("Episode %d", en)
			}
			stillURL := strings.TrimSpace(epMeta.StillURL)
			if stillURL == "" {
				stillURL = best.ThumbURL
			}
			runtimeSec := epMeta.RuntimeSec
			if runtimeSec <= 0 {
				runtimeSec = best.DurationSec
			}
			eps = append(eps, catalogEpisodeGroupDTO{
				Season:           sn,
				Episode:          en,
				Name:             epName,
				Overview:         epMeta.Overview,
				AirDate:          epMeta.AirDate,
				StillURL:         stillURL,
				RuntimeSec:       runtimeSec,
				ResumePositionMs: epProg.PositionMs,
				ResumeDurationMs: epProg.DurationMs,
				Completed:        epProg.Completed,
				BestFile:         &best,
				Editions:         editions,
			})
		}
		out = append(out, catalogSeasonDTO{
			Season:   sn,
			Episodes: eps,
		})
	}
	return out
}

func (s *Server) toTitleDTOs(baseURL, rawToken string, items []db.CatalogTitle) []catalogTitleDTO {
	out := make([]catalogTitleDTO, 0, len(items))
	for _, item := range items {
		out = append(out, s.toTitleDTO(baseURL, rawToken, item))
	}
	return out
}

func (s *Server) toTitleDTO(baseURL, rawToken string, t db.CatalogTitle) catalogTitleDTO {
	thumbChID := t.ThumbChannelID
	thumbTarget := t.ThumbMsgID
	if thumbTarget <= 0 {
		thumbChID = t.BestChannelID
		thumbTarget = t.BestMsgID
	}
	localThumbURL := ""
	if thumbTarget > 0 {
		localThumbURL = s.buildThumbURLInChannel(baseURL, thumbChID, thumbTarget, rawToken)
	}
	posterURL := t.PosterURL
	if posterURL == "" {
		posterURL = localThumbURL
	}
	backdropURL := t.BackdropURL
	if backdropURL == "" {
		backdropURL = posterURL
	}

	var bestStreamURL, bestDownloadURL string
	playChID := t.BestChannelID
	playMsgID := t.ResumeMsgID
	if playMsgID <= 0 {
		playMsgID = t.BestMsgID
	}
	if playMsgID > 0 {
		if tok, err := s.signMsgToken(playChID, playMsgID, s.cfg.GetLinkTTL()); err == nil {
			name := t.BestFileName
			if name == "" {
				name = fmt.Sprintf("video_%d.mp4", playMsgID)
			}
			escaped := url.PathEscape(name)
			bestStreamURL = fmt.Sprintf("%s/stream/%s/%s", baseURL, tok, escaped)
			bestDownloadURL = fmt.Sprintf("%s/dl/%s/%s", baseURL, tok, escaped)
		}
	}

	return catalogTitleDTO{
		ID:               t.ID,
		CanonicalKey:     t.CanonicalKey,
		MediaType:        t.MediaType,
		Title:            t.Title,
		OriginalTitle:    t.OriginalTitle,
		Year:             t.Year,
		Overview:         t.Overview,
		Rating:           t.Rating,
		Genres:           t.Genres,
		TMDBID:           t.TMDBID,
		PosterURL:        posterURL,
		BackdropURL:      backdropURL,
		ThumbURL:         localThumbURL,
		ThumbMsgID:       t.ThumbMsgID,
		RuntimeSec:       t.RuntimeSec,
		FileCount:        t.FileCount,
		EpisodeCount:     t.EpisodeCount,
		BestChannelID:    t.BestChannelID,
		BestMsgID:        t.BestMsgID,
		BestFileName:     t.BestFileName,
		BestQualityLabel: t.BestQualityLabel,
		BestSize:         t.BestSize,
		BestStreamURL:    bestStreamURL,
		BestDownloadURL:  bestDownloadURL,
		ResumeMsgID:      t.ResumeMsgID,
		ResumePositionMs: t.ResumePositionMs,
		ResumeDurationMs: t.ResumeDurationMs,
		InMyList:         t.InMyList,
	}
}

func (s *Server) healthyClusterHostLabels() []string {
	var out []string
	if s.nodes == nil {
		return out
	}
	for _, rn := range s.nodes.Statuses() {
		if !rn.Healthy {
			continue
		}
		if u, err := url.Parse(rn.URL); err == nil && u.Host != "" {
			out = append(out, u.Host)
		}
	}
	return out
}

func (s *Server) signMsgToken(channelID int64, msgID int, ttl time.Duration) (string, error) {
	if channelID > 0 {
		return s.signer.SignForChannel(channelID, msgID, ttl)
	}
	return s.signer.Sign(msgID, ttl)
}

func (s *Server) buildThumbURL(baseURL string, msgID int, rawToken string) string {
	return s.buildThumbURLInChannel(baseURL, 0, msgID, rawToken)
}

func (s *Server) buildThumbURLInChannel(baseURL string, channelID int64, msgID int, rawToken string) string {
	u := fmt.Sprintf("%s/api/app/thumb/%d", baseURL, msgID)
	sep := "?"
	if rawToken != "" {
		u += sep + "token=" + url.QueryEscape(rawToken)
		sep = "&"
	}
	if channelID > 0 {
		u += sep + "ch=" + strconv.FormatInt(channelID, 10)
	}
	return u
}

func (s *Server) totalClusterBots() int {
	total := 0
	if s.adminPool != nil {
		for _, snap := range s.adminPool.Snapshots() {
			if snap.Healthy {
				total++
			}
		}
	}
	if s.nodes != nil {
		for _, rn := range s.nodes.Statuses() {
			if rn.Healthy {
				if rn.BotWorkers > 0 {
					total += rn.BotWorkers
				} else {
					total++
				}
			}
		}
	}
	if total == 0 {
		total = 1
	}
	return total
}
