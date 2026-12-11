package config

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap/zapcore"
)

const (
	settingsFileName       = "settings.json"
	currentSettingsVersion = 3
	// DefaultAdminPath relocates the Admin Panel away from the legacy /admin endpoint.
	DefaultAdminPath = "/ops"
)

// SettingsBackend persists serialized node settings outside local container storage (e.g. PostgreSQL).
type SettingsBackend interface {
	LoadSettingsPayload(ctx context.Context, nodeKey string) ([]byte, error)
	SaveSettingsPayload(ctx context.Context, nodeKey string, payload []byte) error
}

// RuntimeSettings represents the live, hot-reloadable configuration persisted to settings.json / PostgreSQL.
type RuntimeSettings struct {
	BaseURL              string   `json:"base_url"`
	LinkTTL              string   `json:"link_ttl"`
	StreamPrefetchChunks int      `json:"stream_prefetch_chunks"`
	StreamStripeBots     int      `json:"stream_stripe_bots"`
	MaxConcurrentStreams int      `json:"max_concurrent_streams"`
	MaxStreamsPerIP      int      `json:"max_streams_per_ip"`
	ChunkCacheMB         int      `json:"chunk_cache_mb"`
	UserRateLimitPerMin  int      `json:"user_rate_limit_per_min"`
	LogDropAuthor        bool     `json:"log_drop_author"`
	LogLevel             string   `json:"log_level"`
	OwnerIDs             []int64  `json:"owner_ids"`
	AllowedUsers         []int64  `json:"allowed_users"`
	BannedUsers          []int64  `json:"banned_users"`
	BrandName            string   `json:"brand_name"`
	EnableWatchPlayer    bool     `json:"enable_watch_player"`
	EnableBatchLinks     bool     `json:"enable_batch_links"`
	MaintenanceMode      bool     `json:"maintenance_mode"`
	WorkerNodes          []string `json:"worker_nodes"`
	StreamWorkerNodes    []string `json:"stream_worker_nodes"`
	StreamOverflowPct    int      `json:"stream_overflow_pct"`
	WorkerRoutingMode    string   `json:"worker_routing_mode"`
	WorkerIncludeSelf    bool     `json:"worker_include_self"`
	KeepAliveEnabled        bool     `json:"keepalive_enabled"`
	KeepAliveIntervalSec    int      `json:"keepalive_interval_sec"`
	KeepAliveIncludeWorkers bool     `json:"keepalive_include_workers"`
	KeepAliveURLs           []string `json:"keepalive_urls"`
	TMDBAPIKey              string   `json:"tmdb_api_key"`
	AppAccessKey            string   `json:"app_access_key"`
	EnableAppSignup         bool     `json:"enable_app_signup"`
	DuplicateEditionPolicy  string   `json:"duplicate_edition_policy"`
	AutoDeleteDuplicates    bool     `json:"auto_delete_duplicates"`
	AdminPath               string   `json:"admin_path"`
	AdminStealth            bool     `json:"admin_stealth"`
	AppVersion              string   `json:"app_version"`
	AppAPKMsgID             int      `json:"app_apk_msg_id"`
	AppAPKURL               string   `json:"app_apk_url"`
	AppAPKFileName          string   `json:"app_apk_file_name"`
	AppAPKSize              int64    `json:"app_apk_size"`
	AppAPKSHA256            string   `json:"app_apk_sha256"`
	AppReleaseNotes         string   `json:"app_release_notes"`
}

// RuntimePatch updates any non-nil runtime field atomically.
type RuntimePatch struct {
	BaseURL              *string  `json:"base_url,omitempty"`
	LinkTTL              *string  `json:"link_ttl,omitempty"`
	StreamPrefetchChunks *int     `json:"stream_prefetch_chunks,omitempty"`
	StreamStripeBots     *int     `json:"stream_stripe_bots,omitempty"`
	MaxConcurrentStreams *int     `json:"max_concurrent_streams,omitempty"`
	MaxStreamsPerIP      *int     `json:"max_streams_per_ip,omitempty"`
	ChunkCacheMB         *int     `json:"chunk_cache_mb,omitempty"`
	UserRateLimitPerMin  *int     `json:"user_rate_limit_per_min,omitempty"`
	LogDropAuthor        *bool    `json:"log_drop_author,omitempty"`
	LogLevel             *string  `json:"log_level,omitempty"`
	OwnerIDs             *[]int64 `json:"owner_ids,omitempty"`
	AllowedUsers         *[]int64 `json:"allowed_users,omitempty"`
	BannedUsers          *[]int64 `json:"banned_users,omitempty"`
	BrandName            *string  `json:"brand_name,omitempty"`
	EnableWatchPlayer    *bool     `json:"enable_watch_player,omitempty"`
	EnableBatchLinks     *bool     `json:"enable_batch_links,omitempty"`
	MaintenanceMode      *bool     `json:"maintenance_mode,omitempty"`
	WorkerNodes             *[]string `json:"worker_nodes,omitempty"`
	StreamWorkerNodes       *[]string `json:"stream_worker_nodes,omitempty"`
	StreamOverflowPct       *int      `json:"stream_overflow_pct,omitempty"`
	WorkerRoutingMode       *string   `json:"worker_routing_mode,omitempty"`
	WorkerIncludeSelf       *bool     `json:"worker_include_self,omitempty"`
	KeepAliveEnabled        *bool     `json:"keepalive_enabled,omitempty"`
	KeepAliveIntervalSec    *int      `json:"keepalive_interval_sec,omitempty"`
	KeepAliveIncludeWorkers *bool     `json:"keepalive_include_workers,omitempty"`
	KeepAliveURLs           *[]string `json:"keepalive_urls,omitempty"`
	TMDBAPIKey              *string   `json:"tmdb_api_key,omitempty"`
	AppAccessKey            *string   `json:"app_access_key,omitempty"`
	EnableAppSignup         *bool     `json:"enable_app_signup,omitempty"`
	DuplicateEditionPolicy  *string   `json:"duplicate_edition_policy,omitempty"`
	AutoDeleteDuplicates    *bool     `json:"auto_delete_duplicates,omitempty"`
	AdminPath               *string   `json:"admin_path,omitempty"`
	AdminStealth            *bool     `json:"admin_stealth,omitempty"`
	AppVersion              *string   `json:"app_version,omitempty"`
	AppAPKMsgID             *int      `json:"app_apk_msg_id,omitempty"`
	AppAPKURL               *string   `json:"app_apk_url,omitempty"`
	AppAPKFileName          *string   `json:"app_apk_file_name,omitempty"`
	AppAPKSize              *int64    `json:"app_apk_size,omitempty"`
	AppAPKSHA256            *string   `json:"app_apk_sha256,omitempty"`
	AppReleaseNotes         *string   `json:"app_release_notes,omitempty"`
	AdminUser               *string   `json:"admin_user,omitempty"`
	NewAdminPassword     *string   `json:"new_admin_password,omitempty"`
}

// BootSummary returns read-only/masked bootstrap config for the Admin UI.
type BootSummary struct {
	APIID               int    `json:"api_id"`
	APIHashMasked       string `json:"api_hash_masked"`
	BotTokenMasked      string `json:"bot_token_masked"`
	LogChannel          string `json:"log_channel"`
	MultiTokenCount     int    `json:"multi_token_count"`
	TGFilePoolSize      int    `json:"tg_file_pool_size"`
	Port                string `json:"port"`
	BotMode             string `json:"bot_mode"`
	StreamAppOnly       bool   `json:"stream_app_only"`
	NodeKey             string `json:"node_key"`
	MainBaseURL         string `json:"main_base_url,omitempty"`
	DatabaseMode        string `json:"database_mode"`
	SessionDir          string `json:"session_dir"`
	DataDir             string `json:"data_dir"`
	SecretMode          string `json:"secret_mode"`
	SecretFingerprint   string `json:"secret_fingerprint"`
	AdminUser           string `json:"admin_user"`
	AdminPasswordSource string `json:"admin_password_source"`
	AdminPath           string `json:"admin_path"`
	AdminStealth        bool   `json:"admin_stealth"`
}

type persistedSettingsFile struct {
	Version           int              `json:"version"`
	Runtime           *RuntimeSettings `json:"runtime,omitempty"`
	AutoSecretHex     string           `json:"auto_secret_hex,omitempty"`
	AdminUser         string           `json:"admin_user,omitempty"`
	AdminPasswordHash string           `json:"admin_password_hash,omitempty"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

func parseZapLevel(lvl string) zapcore.Level {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return zapcore.DebugLevel
	case "warn", "warning":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	default:
		return zapcore.InfoLevel
	}
}

func (c *Config) resolveWritableDataDir() string {
	candidates := make([]string, 0, 4)
	if c.DataDir != "" {
		candidates = append(candidates, c.DataDir)
	}
	if c.SessionDir != "" {
		candidates = append(candidates, filepath.Dir(filepath.Clean(c.SessionDir)))
	}
	candidates = append(candidates, "/data", "./data", filepath.Join(os.TempDir(), "tg-dirl"))

	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			continue
		}
		testFile := filepath.Join(dir, ".writecheck")
		if err := os.WriteFile(testFile, []byte("ok"), 0o600); err == nil {
			_ = os.Remove(testFile)
			return dir
		}
	}
	return filepath.Join(os.TempDir(), "tg-dirl")
}

func (c *Config) settingsPath() string {
	c.mu.RLock()
	dir := c.DataDir
	c.mu.RUnlock()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, settingsFileName)
}

func (c *Config) initDataDirAndPersistedState(needSecret bool) error {
	dir := c.resolveWritableDataDir()
	c.DataDir = dir

	path := filepath.Join(dir, settingsFileName)
	var persisted persistedSettingsFile
	hasFile := false

	raw, err := os.ReadFile(path)
	if err == nil {
		if jErr := json.Unmarshal(raw, &persisted); jErr == nil {
			hasFile = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}

	dirty := false
	if hasFile && persisted.Runtime != nil {
		_ = c.applyRuntimeWithVersionLocked(persisted.Runtime, persisted.Version)
	}

	if needSecret {
		if persisted.AutoSecretHex != "" {
			if decoded, hErr := hex.DecodeString(persisted.AutoSecretHex); hErr == nil && len(decoded) >= 16 {
				c.SecretKey = decoded
				c.PersistedSecret = true
			}
		}
		if len(c.SecretKey) == 0 {
			buf := make([]byte, 32)
			if _, rErr := rand.Read(buf); rErr != nil {
				return fmt.Errorf("generate secret: %w", rErr)
			}
			c.SecretKey = buf
			persisted.AutoSecretHex = hex.EncodeToString(buf)
			c.PersistedSecret = true
			dirty = true
		}
	}

	if persisted.AdminUser != "" && os.Getenv("ADMIN_USER") == "" {
		c.AdminUser = persisted.AdminUser
	}
	if c.AdminUser == "" {
		c.AdminUser = "admin"
	}

	if persisted.AdminPasswordHash != "" {
		c.AdminPasswordHash = persisted.AdminPasswordHash
	} else if c.AdminPassword == "" {
		genPass, gErr := generatePassword(16)
		if gErr != nil {
			return fmt.Errorf("generate admin password: %w", gErr)
		}
		hash, hErr := hashPassword(genPass)
		if hErr != nil {
			return hErr
		}
		c.AdminPasswordHash = hash
		c.InitialAdminPassword = genPass
		c.GeneratedAdminPassword = true
		persisted.AdminPasswordHash = hash
		persisted.AdminUser = c.AdminUser
		dirty = true
	}

	if dirty {
		_ = c.writePersistedLocked(&persisted)
	}
	return nil
}

func (c *Config) applyRuntimeLocked(rt *RuntimeSettings) error {
	return c.applyRuntimeWithVersionLocked(rt, currentSettingsVersion)
}

func (c *Config) applyRuntimeWithVersionLocked(rt *RuntimeSettings, version int) error {
	if rt == nil {
		return nil
	}
	if u := strings.TrimRight(strings.TrimSpace(rt.BaseURL), "/"); u != "" {
		c.BaseURL = u
	}
	rawTTL := strings.TrimSpace(rt.LinkTTL)
	if rawTTL == "" || rawTTL == "0" {
		c.LinkTTL = 0
	} else {
		ttl, err := time.ParseDuration(rawTTL)
		if err != nil || ttl < 0 {
			return fmt.Errorf("invalid link_ttl %q", rawTTL)
		}
		c.LinkTTL = ttl
	}
	if rt.StreamPrefetchChunks >= 1 && rt.StreamPrefetchChunks <= 32 {
		c.StreamPrefetchChunks = rt.StreamPrefetchChunks
	}
	if rt.StreamStripeBots >= 0 && rt.StreamStripeBots <= 8 {
		c.StreamStripeBots = rt.StreamStripeBots
	}
	if rt.MaxConcurrentStreams >= 1 && rt.MaxConcurrentStreams <= 2048 {
		c.MaxConcurrentStreams = rt.MaxConcurrentStreams
	}
	if rt.MaxStreamsPerIP >= 1 && rt.MaxStreamsPerIP <= 512 {
		c.MaxStreamsPerIP = rt.MaxStreamsPerIP
	}
	if rt.ChunkCacheMB >= 0 && rt.ChunkCacheMB <= 2048 {
		c.ChunkCacheMB = rt.ChunkCacheMB
	}
	if rt.UserRateLimitPerMin >= 0 && rt.UserRateLimitPerMin <= 10000 {
		c.UserRateLimitPerMn = rt.UserRateLimitPerMin
	}
	c.LogDropAuthor = rt.LogDropAuthor
	if lvl := strings.ToLower(strings.TrimSpace(rt.LogLevel)); lvl != "" {
		c.LogLevel = lvl
		if c.hasAtomicLevel {
			c.AtomicLogLevel.SetLevel(parseZapLevel(lvl))
		}
	}
	if rt.OwnerIDs != nil {
		c.OwnerIDs = sliceToSet(rt.OwnerIDs)
	}
	if rt.AllowedUsers != nil {
		c.AllowedUsers = sliceToSet(rt.AllowedUsers)
	}
	if rt.BannedUsers != nil {
		c.BannedUsers = sliceToSet(rt.BannedUsers)
	}
	if brand := strings.TrimSpace(rt.BrandName); brand != "" {
		c.BrandName = brand
	}
	c.EnableWatchPlayer = rt.EnableWatchPlayer
	c.EnableBatchLinks = rt.EnableBatchLinks
	c.MaintenanceMode = rt.MaintenanceMode
	if rt.WorkerNodes != nil {
		c.WorkerNodes = NormalizeWorkerNodes(rt.WorkerNodes)
	}
	if rt.StreamWorkerNodes != nil {
		c.StreamWorkerNodes = NormalizeWorkerNodes(rt.StreamWorkerNodes)
	}
	if rt.StreamOverflowPct >= 10 && rt.StreamOverflowPct <= 100 {
		c.StreamOverflowPct = rt.StreamOverflowPct
	}
	wMode := strings.ToLower(strings.TrimSpace(rt.WorkerRoutingMode))
	if wMode == "mirror" || wMode == "redirect" || wMode == "split" || wMode == "off" {
		c.WorkerRoutingMode = wMode
	} else if wMode != "" {
		return fmt.Errorf("invalid worker_routing_mode %q", rt.WorkerRoutingMode)
	}
	c.WorkerIncludeSelf = rt.WorkerIncludeSelf
	if rt.KeepAliveIntervalSec >= 30 && rt.KeepAliveIntervalSec <= 3600 {
		c.KeepAliveEnabled = rt.KeepAliveEnabled
		c.KeepAliveIntervalSec = rt.KeepAliveIntervalSec
		c.KeepAliveIncludeWorkers = rt.KeepAliveIncludeWorkers
	}
	if rt.KeepAliveURLs != nil {
		c.KeepAliveURLs = NormalizeWorkerNodes(rt.KeepAliveURLs)
	}
	if version >= 2 {
		c.TMDBAPIKey = strings.TrimSpace(rt.TMDBAPIKey)
		c.AppAccessKey = strings.TrimSpace(rt.AppAccessKey)
		c.EnableAppSignup = rt.EnableAppSignup
		c.AutoDeleteDuplicates = rt.AutoDeleteDuplicates
		if pol := strings.ToLower(strings.TrimSpace(rt.DuplicateEditionPolicy)); pol == "keep_all_versions" {
			c.DuplicateEditionPolicy = "keep_all_versions"
		} else {
			c.DuplicateEditionPolicy = "keep_best"
		}
	} else {
		if strings.TrimSpace(rt.TMDBAPIKey) != "" {
			c.TMDBAPIKey = strings.TrimSpace(rt.TMDBAPIKey)
		}
		if strings.TrimSpace(rt.AppAccessKey) != "" {
			c.AppAccessKey = strings.TrimSpace(rt.AppAccessKey)
		}
		if strings.EqualFold(strings.TrimSpace(rt.DuplicateEditionPolicy), "keep_all_versions") {
			c.DuplicateEditionPolicy = "keep_all_versions"
		}
	}
	if version >= 3 {
		if ap := strings.TrimSpace(rt.AdminPath); ap != "" {
			if norm, err := NormalizeAdminPath(ap); err == nil {
				c.AdminPath = norm
			}
		}
		c.AdminStealth = rt.AdminStealth
		if v := strings.TrimSpace(rt.AppVersion); v != "" {
			c.AppVersion = v
		}
		c.AppAPKMsgID = rt.AppAPKMsgID
		c.AppAPKURL = strings.TrimRight(strings.TrimSpace(rt.AppAPKURL), "/")
		if fn := strings.TrimSpace(rt.AppAPKFileName); fn != "" {
			c.AppAPKFileName = fn
		}
		if rt.AppAPKSize >= 0 {
			c.AppAPKSize = rt.AppAPKSize
		}
		c.AppAPKSHA256 = strings.TrimSpace(rt.AppAPKSHA256)
		c.AppReleaseNotes = strings.TrimSpace(rt.AppReleaseNotes)
	}
	return nil
}

// SnapshotRuntime returns a consistent snapshot of all mutable runtime settings.
func (c *Config) SnapshotRuntime() RuntimeSettings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapshotRuntimeLocked()
}

func (c *Config) snapshotRuntimeLocked() RuntimeSettings {
	ttlStr := "0"
	if c.LinkTTL > 0 {
		ttlStr = c.LinkTTL.String()
	}
	return RuntimeSettings{
		BaseURL:              c.BaseURL,
		LinkTTL:              ttlStr,
		StreamPrefetchChunks: c.StreamPrefetchChunks,
		StreamStripeBots:     clampStripeBotsEnv(c.StreamStripeBots),
		MaxConcurrentStreams: c.MaxConcurrentStreams,
		MaxStreamsPerIP:      c.MaxStreamsPerIP,
		ChunkCacheMB:         c.ChunkCacheMB,
		UserRateLimitPerMin:  c.UserRateLimitPerMn,
		LogDropAuthor:        c.LogDropAuthor,
		LogLevel:             c.LogLevel,
		OwnerIDs:             setToSortedSlice(c.OwnerIDs),
		AllowedUsers:         setToSortedSlice(c.AllowedUsers),
		BannedUsers:          setToSortedSlice(c.BannedUsers),
		BrandName:            c.effectiveBrandLocked(),
		EnableWatchPlayer:    c.EnableWatchPlayer,
		EnableBatchLinks:     c.EnableBatchLinks,
		MaintenanceMode:      c.MaintenanceMode,
		WorkerNodes:             cloneStringSlice(c.WorkerNodes),
		StreamWorkerNodes:       cloneStringSlice(c.StreamWorkerNodes),
		StreamOverflowPct:       c.effectiveStreamOverflowPctLocked(),
		WorkerRoutingMode:       c.effectiveWorkerRoutingLocked(),
		WorkerIncludeSelf:       c.WorkerIncludeSelf,
		KeepAliveEnabled:        c.KeepAliveEnabled,
		KeepAliveIntervalSec:    c.effectiveKeepAliveIntervalLocked(),
		KeepAliveIncludeWorkers: c.KeepAliveIncludeWorkers,
		KeepAliveURLs:           cloneStringSlice(c.KeepAliveURLs),
		TMDBAPIKey:              c.TMDBAPIKey,
		AppAccessKey:            c.AppAccessKey,
		EnableAppSignup:         c.EnableAppSignup,
		DuplicateEditionPolicy:  c.effectiveDupPolicyLocked(),
		AutoDeleteDuplicates:    c.AutoDeleteDuplicates,
		AdminPath:               c.effectiveAdminPathLocked(),
		AdminStealth:            c.AdminStealth,
		AppVersion:              c.effectiveAppVersionLocked(),
		AppAPKMsgID:             c.AppAPKMsgID,
		AppAPKURL:               c.AppAPKURL,
		AppAPKFileName:          c.effectiveAppAPKFileNameLocked(),
		AppAPKSize:              c.AppAPKSize,
		AppAPKSHA256:            c.AppAPKSHA256,
		AppReleaseNotes:         c.AppReleaseNotes,
	}
}

func (c *Config) effectiveAdminPathLocked() string {
	if norm, err := NormalizeAdminPath(c.AdminPath); err == nil {
		return norm
	}
	return DefaultAdminPath
}

func (c *Config) effectiveAppVersionLocked() string {
	v := strings.TrimSpace(c.AppVersion)
	if v == "" {
		return "1.0.0"
	}
	return v
}

func (c *Config) effectiveAppAPKFileNameLocked() string {
	n := strings.TrimSpace(c.AppAPKFileName)
	if n == "" {
		return "AuroraPlay.apk"
	}
	return n
}

func (c *Config) effectiveDupPolicyLocked() string {
	if strings.EqualFold(strings.TrimSpace(c.DuplicateEditionPolicy), "keep_all_versions") {
		return "keep_all_versions"
	}
	return "keep_best"
}

func (c *Config) effectiveKeepAliveIntervalLocked() int {
	if c.KeepAliveIntervalSec < 30 {
		return 240
	}
	if c.KeepAliveIntervalSec > 3600 {
		return 3600
	}
	return c.KeepAliveIntervalSec
}

func (c *Config) effectiveStreamOverflowPctLocked() int {
	if c.StreamOverflowPct < 10 || c.StreamOverflowPct > 100 {
		return 85
	}
	return c.StreamOverflowPct
}

func (c *Config) effectiveWorkerRoutingLocked() string {
	switch c.WorkerRoutingMode {
	case "redirect", "split", "off":
		return c.WorkerRoutingMode
	default:
		return "mirror"
	}
}

func (c *Config) effectiveBrandLocked() string {
	if strings.TrimSpace(c.BrandName) == "" {
		return "tg-dirl"
	}
	return c.BrandName
}

// ApplyRuntimePatch validates, applies live, and persists runtime settings changes.
func (c *Config) ApplyRuntimePatch(p RuntimePatch) (RuntimeSettings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	next := c.snapshotRuntimeLocked()
	if p.BaseURL != nil {
		u := strings.TrimRight(strings.TrimSpace(*p.BaseURL), "/")
		if u == "" || (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) {
			return next, errors.New("base_url must start with http:// or https://")
		}
		next.BaseURL = u
	}
	if p.LinkTTL != nil {
		raw := strings.TrimSpace(*p.LinkTTL)
		if raw == "" || raw == "0" {
			next.LinkTTL = "0"
		} else {
			d, err := time.ParseDuration(raw)
			if err != nil || d < 0 {
				return next, fmt.Errorf("invalid link_ttl %q", raw)
			}
			next.LinkTTL = d.String()
		}
	}
	if p.StreamPrefetchChunks != nil {
		if *p.StreamPrefetchChunks < 1 || *p.StreamPrefetchChunks > 32 {
			return next, errors.New("stream_prefetch_chunks must be between 1 and 32")
		}
		next.StreamPrefetchChunks = *p.StreamPrefetchChunks
	}
	if p.StreamStripeBots != nil {
		if *p.StreamStripeBots < 0 || *p.StreamStripeBots > 8 {
			return next, errors.New("stream_stripe_bots must be between 0 (auto) and 8")
		}
		next.StreamStripeBots = *p.StreamStripeBots
	}
	if p.MaxConcurrentStreams != nil {
		if *p.MaxConcurrentStreams < 1 || *p.MaxConcurrentStreams > 2048 {
			return next, errors.New("max_concurrent_streams must be between 1 and 2048")
		}
		next.MaxConcurrentStreams = *p.MaxConcurrentStreams
	}
	if p.MaxStreamsPerIP != nil {
		if *p.MaxStreamsPerIP < 1 || *p.MaxStreamsPerIP > 512 {
			return next, errors.New("max_streams_per_ip must be between 1 and 512")
		}
		next.MaxStreamsPerIP = *p.MaxStreamsPerIP
	}
	if p.ChunkCacheMB != nil {
		if *p.ChunkCacheMB < 0 || *p.ChunkCacheMB > 2048 {
			return next, errors.New("chunk_cache_mb must be between 0 and 2048")
		}
		next.ChunkCacheMB = *p.ChunkCacheMB
	}
	if p.UserRateLimitPerMin != nil {
		if *p.UserRateLimitPerMin < 0 || *p.UserRateLimitPerMin > 10000 {
			return next, errors.New("user_rate_limit_per_min must be between 0 and 10000")
		}
		next.UserRateLimitPerMin = *p.UserRateLimitPerMin
	}
	if p.LogDropAuthor != nil {
		next.LogDropAuthor = *p.LogDropAuthor
	}
	if p.LogLevel != nil {
		lvl := strings.ToLower(strings.TrimSpace(*p.LogLevel))
		switch lvl {
		case "debug", "info", "warn", "error":
			next.LogLevel = lvl
		default:
			return next, errors.New("log_level must be debug, info, warn, or error")
		}
	}
	if p.OwnerIDs != nil {
		next.OwnerIDs = dedupeSorted(*p.OwnerIDs)
	}
	if p.AllowedUsers != nil {
		next.AllowedUsers = dedupeSorted(*p.AllowedUsers)
	}
	if p.BannedUsers != nil {
		next.BannedUsers = dedupeSorted(*p.BannedUsers)
	}
	if p.BrandName != nil {
		b := strings.TrimSpace(*p.BrandName)
		if b == "" {
			b = "tg-dirl"
		}
		if len(b) > 64 {
			b = b[:64]
		}
		next.BrandName = b
	}
	if p.EnableWatchPlayer != nil {
		next.EnableWatchPlayer = *p.EnableWatchPlayer
	}
	if p.EnableBatchLinks != nil {
		next.EnableBatchLinks = *p.EnableBatchLinks
	}
	if p.MaintenanceMode != nil {
		next.MaintenanceMode = *p.MaintenanceMode
	}
	if p.WorkerNodes != nil {
		next.WorkerNodes = NormalizeWorkerNodes(*p.WorkerNodes)
	}
	if p.StreamWorkerNodes != nil {
		next.StreamWorkerNodes = NormalizeWorkerNodes(*p.StreamWorkerNodes)
	}
	if p.StreamOverflowPct != nil {
		if *p.StreamOverflowPct < 10 || *p.StreamOverflowPct > 100 {
			return next, errors.New("stream_overflow_pct must be between 10 and 100")
		}
		next.StreamOverflowPct = *p.StreamOverflowPct
	}
	if p.WorkerRoutingMode != nil {
		rm := strings.ToLower(strings.TrimSpace(*p.WorkerRoutingMode))
		if rm != "mirror" && rm != "redirect" && rm != "split" && rm != "off" {
			return next, errors.New("worker_routing_mode must be mirror, redirect, split, or off")
		}
		next.WorkerRoutingMode = rm
	}
	if p.WorkerIncludeSelf != nil {
		next.WorkerIncludeSelf = *p.WorkerIncludeSelf
	}
	if p.KeepAliveEnabled != nil {
		next.KeepAliveEnabled = *p.KeepAliveEnabled
	}
	if p.KeepAliveIntervalSec != nil {
		if *p.KeepAliveIntervalSec < 30 || *p.KeepAliveIntervalSec > 3600 {
			return next, errors.New("keepalive_interval_sec must be between 30 and 3600")
		}
		next.KeepAliveIntervalSec = *p.KeepAliveIntervalSec
	}
	if p.KeepAliveIncludeWorkers != nil {
		next.KeepAliveIncludeWorkers = *p.KeepAliveIncludeWorkers
	}
	if p.KeepAliveURLs != nil {
		next.KeepAliveURLs = NormalizeWorkerNodes(*p.KeepAliveURLs)
	}
	if p.TMDBAPIKey != nil {
		next.TMDBAPIKey = strings.TrimSpace(*p.TMDBAPIKey)
	}
	if p.AppAccessKey != nil {
		next.AppAccessKey = strings.TrimSpace(*p.AppAccessKey)
	}
	if p.EnableAppSignup != nil {
		next.EnableAppSignup = *p.EnableAppSignup
	}
	if p.DuplicateEditionPolicy != nil {
		pol := strings.ToLower(strings.TrimSpace(*p.DuplicateEditionPolicy))
		if pol != "keep_best" && pol != "keep_all_versions" {
			return next, errors.New("duplicate_edition_policy must be keep_best or keep_all_versions")
		}
		next.DuplicateEditionPolicy = pol
	}
	if p.AutoDeleteDuplicates != nil {
		next.AutoDeleteDuplicates = *p.AutoDeleteDuplicates
	}
	if p.AdminPath != nil {
		norm, err := NormalizeAdminPath(*p.AdminPath)
		if err != nil {
			return next, err
		}
		next.AdminPath = norm
	}
	if p.AdminStealth != nil {
		next.AdminStealth = *p.AdminStealth
	}
	if p.AppVersion != nil {
		v := strings.TrimSpace(*p.AppVersion)
		if len(v) > 32 {
			return next, errors.New("app_version must be at most 32 characters")
		}
		if v == "" {
			v = "1.0.0"
		}
		next.AppVersion = v
	}
	if p.AppAPKMsgID != nil {
		if *p.AppAPKMsgID < 0 {
			return next, errors.New("app_apk_msg_id cannot be negative")
		}
		next.AppAPKMsgID = *p.AppAPKMsgID
	}
	if p.AppAPKURL != nil {
		u := strings.TrimRight(strings.TrimSpace(*p.AppAPKURL), "/")
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return next, errors.New("app_apk_url must start with http:// or https://")
		}
		next.AppAPKURL = u
	}
	if p.AppAPKFileName != nil {
		fn := strings.TrimSpace(*p.AppAPKFileName)
		if fn == "" {
			fn = "AuroraPlay.apk"
		}
		if len(fn) > 120 {
			fn = fn[:120]
		}
		next.AppAPKFileName = fn
	}
	if p.AppAPKSize != nil {
		if *p.AppAPKSize < 0 {
			return next, errors.New("app_apk_size cannot be negative")
		}
		next.AppAPKSize = *p.AppAPKSize
	}
	if p.AppAPKSHA256 != nil {
		next.AppAPKSHA256 = strings.ToLower(strings.TrimSpace(*p.AppAPKSHA256))
	}
	if p.AppReleaseNotes != nil {
		notes := strings.TrimSpace(*p.AppReleaseNotes)
		if len(notes) > 1000 {
			notes = notes[:1000]
		}
		next.AppReleaseNotes = notes
	}

	if err := c.applyRuntimeLocked(&next); err != nil {
		return next, err
	}

	if p.AdminUser != nil {
		u := strings.TrimSpace(*p.AdminUser)
		if u == "" || len(u) > 64 {
			return next, errors.New("admin_user must be 1-64 characters")
		}
		c.AdminUser = u
	}
	if p.NewAdminPassword != nil {
		pw := strings.TrimSpace(*p.NewAdminPassword)
		if len(pw) < 6 {
			return next, errors.New("new_admin_password must be at least 6 characters")
		}
		h, err := hashPassword(pw)
		if err != nil {
			return next, err
		}
		c.AdminPasswordHash = h
		c.AdminPassword = ""
		c.GeneratedAdminPassword = false
		c.InitialAdminPassword = ""
	}

	if c.DataDir != "" || c.settingsBackend != nil {
		if err := c.saveCurrentLocked(); err != nil {
			return c.snapshotRuntimeLocked(), err
		}
	}
	return c.snapshotRuntimeLocked(), nil
}

// ResetToEnvDefaults restores runtime settings back to startup env/.env values.
func (c *Config) ResetToEnvDefaults() (RuntimeSettings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.envDefaults == nil {
		return c.snapshotRuntimeLocked(), nil
	}
	cp := *c.envDefaults
	if err := c.applyRuntimeLocked(&cp); err != nil {
		return c.snapshotRuntimeLocked(), err
	}
	if c.DataDir != "" || c.settingsBackend != nil {
		if err := c.saveCurrentLocked(); err != nil {
			return c.snapshotRuntimeLocked(), err
		}
	}
	return c.snapshotRuntimeLocked(), nil
}

func (c *Config) saveCurrentLocked() error {
	var cur persistedSettingsFile
	if c.DataDir != "" {
		path := filepath.Join(c.DataDir, settingsFileName)
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &cur)
		}
	}
	rt := c.snapshotRuntimeLocked()
	cur.Version = currentSettingsVersion
	cur.Runtime = &rt
	cur.AdminUser = c.AdminUser
	if c.AdminPasswordHash != "" {
		cur.AdminPasswordHash = c.AdminPasswordHash
	}
	if c.PersistedSecret && len(c.SecretKey) >= 16 {
		cur.AutoSecretHex = hex.EncodeToString(c.SecretKey)
	}
	cur.UpdatedAt = time.Now().UTC()
	return c.writePersistedLocked(&cur)
}

func (c *Config) writePersistedLocked(p *persistedSettingsFile) error {
	p.Version = currentSettingsVersion
	p.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if c.settingsBackend != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		dbErr := c.settingsBackend.SaveSettingsPayload(ctx, c.nodeKeyLocked(), data)
		cancel()
		if dbErr != nil {
			return dbErr
		}
	}
	if c.DataDir == "" {
		return nil
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(c.DataDir, settingsFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// VerifyAdminCredentials checks username and password in constant time.
func (c *Config) VerifyAdminCredentials(user, pass string) bool {
	c.mu.RLock()
	wantUser := c.AdminUser
	if wantUser == "" {
		wantUser = "admin"
	}
	hash := c.AdminPasswordHash
	plain := c.AdminPassword
	c.mu.RUnlock()

	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(user)), []byte(wantUser)) != 1 {
		return false
	}
	if hash != "" {
		return verifyPasswordHash(pass, hash)
	}
	if plain == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(pass), []byte(plain)) == 1
}

// VerifyAppAccess verifies mobile app credentials against APP_ACCESS_KEY (if set)
// or Admin credentials (allowing empty username to default to AdminUser), returning a canonical user key.
func (c *Config) VerifyAppAccess(user, pass string) (string, bool) {
	c.mu.RLock()
	appKey := strings.TrimSpace(c.AppAccessKey)
	wantUser := c.AdminUser
	if wantUser == "" {
		wantUser = "admin"
	}
	c.mu.RUnlock()

	pass = strings.TrimSpace(pass)
	if pass == "" {
		return "", false
	}
	u := strings.TrimSpace(user)
	if u == "" {
		u = wantUser
	}
	if appKey != "" && subtle.ConstantTimeCompare([]byte(pass), []byte(appKey)) == 1 {
		return "app:" + strings.ToLower(u), true
	}
	if c.VerifyAdminCredentials(u, pass) {
		return "app:" + strings.ToLower(u), true
	}
	return "", false
}

// GetTMDBAPIKey returns the configured TMDB v3 API key or read access token (if any).
func (c *Config) GetTMDBAPIKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return strings.TrimSpace(c.TMDBAPIKey)
}

// GetDuplicateEditionPolicy returns "keep_best" (default) or "keep_all_versions".
func (c *Config) GetDuplicateEditionPolicy() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if strings.EqualFold(strings.TrimSpace(c.DuplicateEditionPolicy), "keep_all_versions") {
		return "keep_all_versions"
	}
	return "keep_best"
}

// GetAutoDeleteDuplicates reports whether replaced duplicate channel posts should be deleted automatically.
func (c *Config) GetAutoDeleteDuplicates() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.AutoDeleteDuplicates
}

// IsAppSignupEnabled reports whether self-registration of watch-only mobile viewer accounts is open.
func (c *Config) IsAppSignupEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.EnableAppSignup
}

// HashPassword hashes a plaintext password with a random 16-byte salt using SHA-256.
func HashPassword(pw string) (string, error) {
	return hashPassword(pw)
}

// VerifyPasswordHash compares a plaintext password against a salted SHA-256 hash.
func VerifyPasswordHash(pw, encoded string) bool {
	return verifyPasswordHash(pw, encoded)
}

// Thread-safe runtime accessors for hot-reloadable configuration fields.

func (c *Config) GetBaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.BaseURL
}

func (c *Config) GetLinkTTL() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.LinkTTL
}

// NodeKey returns a stable per-node key used to isolate node settings inside shared PostgreSQL.
func (c *Config) NodeKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.nodeKeyLocked()
}

func (c *Config) nodeKeyLocked() string {
	if id := strings.ToLower(strings.TrimSpace(c.NodeID)); id != "" {
		return id
	}
	if c.BaseURL != "" {
		if u, err := url.Parse(c.BaseURL); err == nil && u.Host != "" {
			return strings.ToLower(u.Host)
		}
	}
	return c.effectiveBotModeLocked()
}

// AttachSettingsBackend wires a remote SettingsBackend (such as PostgreSQL) and syncs node settings.
func (c *Config) AttachSettingsBackend(ctx context.Context, backend SettingsBackend) error {
	if backend == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	nodeKey := c.nodeKeyLocked()
	raw, err := backend.LoadSettingsPayload(ctx, nodeKey)
	if err != nil {
		return err
	}
	c.settingsBackend = backend

	if len(raw) == 0 {
		return c.saveCurrentLocked()
	}

	var persisted persistedSettingsFile
	if err := json.Unmarshal(raw, &persisted); err != nil {
		return fmt.Errorf("decode db settings for %s: %w", nodeKey, err)
	}
	if persisted.Runtime != nil {
		if err := c.applyRuntimeWithVersionLocked(persisted.Runtime, persisted.Version); err != nil {
			return err
		}
	}
	if os.Getenv("SECRET_KEY") == "" && persisted.AutoSecretHex != "" {
		if decoded, hErr := hex.DecodeString(persisted.AutoSecretHex); hErr == nil && len(decoded) >= 16 {
			c.SecretKey = decoded
			c.PersistedSecret = true
			c.GeneratedSecret = false
		}
	}
	if persisted.AdminUser != "" && os.Getenv("ADMIN_USER") == "" {
		c.AdminUser = persisted.AdminUser
	}
	if persisted.AdminPasswordHash != "" && os.Getenv("ADMIN_PASSWORD") == "" {
		c.AdminPasswordHash = persisted.AdminPasswordHash
		c.AdminPassword = ""
		c.GeneratedAdminPassword = false
		c.InitialAdminPassword = ""
	}
	// Mirror synced DB settings onto local disk if available.
	if c.DataDir != "" {
		_ = os.MkdirAll(c.DataDir, 0o700)
		path := filepath.Join(c.DataDir, settingsFileName)
		tmp := path + ".tmp"
		if data, mErr := json.MarshalIndent(&persisted, "", "  "); mErr == nil {
			if wErr := os.WriteFile(tmp, data, 0o600); wErr == nil {
				_ = os.Rename(tmp, path)
			}
		}
	}
	return nil
}

// MergeBannedUsers incorporates banned IDs loaded from persistent database storage.
func (c *Config) MergeBannedUsers(ids []int64) {
	if len(ids) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.BannedUsers == nil {
		c.BannedUsers = make(map[int64]struct{}, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, owner := c.OwnerIDs[id]; owner {
			continue
		}
		c.BannedUsers[id] = struct{}{}
	}
}

func (c *Config) GetStreamPrefetchChunks() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.StreamPrefetchChunks < 1 {
		return 1
	}
	return c.StreamPrefetchChunks
}

func (c *Config) GetMaxConcurrentStreams() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.MaxConcurrentStreams < 1 {
		return 1
	}
	return c.MaxConcurrentStreams
}

func (c *Config) GetMaxStreamsPerIP() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.MaxStreamsPerIP < 1 {
		return 1
	}
	return c.MaxStreamsPerIP
}

func (c *Config) GetChunkCacheMB() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ChunkCacheMB
}

func (c *Config) GetUserRateLimitPerMin() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.UserRateLimitPerMn
}

func (c *Config) GetLogDropAuthor() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.LogDropAuthor
}

func (c *Config) GetBrandName() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveBrandLocked()
}

func (c *Config) GetAdminPath() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveAdminPathLocked()
}

func (c *Config) IsAdminStealth() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.AdminStealth
}

// AppReleaseInfo describes the currently published AuroraPlay Android APK metadata.
type AppReleaseInfo struct {
	Version      string `json:"version"`
	MsgID        int    `json:"msg_id"`
	URL          string `json:"url"`
	FileName     string `json:"file_name"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	ReleaseNotes string `json:"release_notes"`
}

func (c *Config) GetAppReleaseInfo() AppReleaseInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return AppReleaseInfo{
		Version:      c.effectiveAppVersionLocked(),
		MsgID:        c.AppAPKMsgID,
		URL:          c.AppAPKURL,
		FileName:     c.effectiveAppAPKFileNameLocked(),
		Size:         c.AppAPKSize,
		SHA256:       c.AppAPKSHA256,
		ReleaseNotes: c.AppReleaseNotes,
	}
}

func (c *Config) GetDataDir() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.DataDir
}

func (c *Config) WatchPlayerEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.EnableWatchPlayer
}

func (c *Config) BatchLinksEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.EnableBatchLinks
}

func (c *Config) IsMaintenanceMode() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.MaintenanceMode
}

func (c *Config) SetMaintenance(enabled bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.MaintenanceMode = enabled
	return c.saveCurrentLocked()
}

func (c *Config) IsWorkerMode() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return strings.EqualFold(c.BotMode, "worker")
}

func (c *Config) IsStreamAppOnly() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.StreamAppOnly
}

func (c *Config) GetMainBaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.MainBaseURL
}

func (c *Config) GetStreamStripeBots() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return clampStripeBotsEnv(c.StreamStripeBots)
}

func (c *Config) GetEffectiveStreamStripeBots() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.StreamStripeBots > 0 {
		return clampStripeBotsEnv(c.StreamStripeBots)
	}
	if c.StreamAppOnly || c.MaxConcurrentStreams >= 44 || c.ChunkCacheMB >= 64 {
		return 3
	}
	return 2
}

func (c *Config) GetWorkerNodes() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneStringSlice(c.WorkerNodes)
}

func (c *Config) GetStreamWorkerNodes() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneStringSlice(c.StreamWorkerNodes)
}

func (c *Config) GetStreamOverflowPct() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveStreamOverflowPctLocked()
}

func (c *Config) GetWorkerRoutingMode() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveWorkerRoutingLocked()
}

func (c *Config) GetWorkerIncludeSelf() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.WorkerIncludeSelf
}

func (c *Config) GetKeepAliveConfig() (enabled bool, intervalSec int, includeWorkers bool, extraURLs []string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.KeepAliveEnabled, c.effectiveKeepAliveIntervalLocked(), c.KeepAliveIncludeWorkers, cloneStringSlice(c.KeepAliveURLs)
}

// GetKeepAliveTargets returns the effective, deduplicated list of external URLs
// the keep-alive pinger should ping on schedule.
func (c *Config) GetKeepAliveTargets() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	self := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	raw := make([]string, 0, len(c.KeepAliveURLs)+len(c.WorkerNodes)+len(c.StreamWorkerNodes))
	if c.KeepAliveIncludeWorkers {
		raw = append(raw, c.WorkerNodes...)
		raw = append(raw, c.StreamWorkerNodes...)
	}
	raw = append(raw, c.KeepAliveURLs...)
	normalized := NormalizeWorkerNodes(raw)
	if self == "" {
		return normalized
	}
	out := make([]string, 0, len(normalized))
	for _, u := range normalized {
		if !strings.EqualFold(u, self) {
			out = append(out, u)
		}
	}
	return out
}

func (c *Config) IsOwner(userID int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if userID == 0 || len(c.OwnerIDs) == 0 {
		return false
	}
	_, ok := c.OwnerIDs[userID]
	return ok
}

func (c *Config) IsUserBanned(userID int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if userID == 0 {
		return false
	}
	if _, owner := c.OwnerIDs[userID]; owner {
		return false
	}
	_, banned := c.BannedUsers[userID]
	return banned
}

func (c *Config) IsUserAllowed(userID int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, owner := c.OwnerIDs[userID]; owner {
		return true
	}
	if _, banned := c.BannedUsers[userID]; banned {
		return false
	}
	if len(c.AllowedUsers) == 0 {
		return true
	}
	_, ok := c.AllowedUsers[userID]
	return ok
}

func (c *Config) BanUser(userID int64, ban bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.BannedUsers == nil {
		c.BannedUsers = make(map[int64]struct{})
	}
	if ban {
		if _, owner := c.OwnerIDs[userID]; owner {
			return errors.New("cannot ban an owner ID")
		}
		c.BannedUsers[userID] = struct{}{}
	} else {
		delete(c.BannedUsers, userID)
	}
	if c.DataDir == "" && c.settingsBackend == nil {
		return nil
	}
	return c.saveCurrentLocked()
}

// GetBootSummary returns masked bootstrap details for the Admin Panel.
func (c *Config) GetBootSummary() BootSummary {
	c.mu.RLock()
	defer c.mu.RUnlock()

	secretMode := "env (SECRET_KEY)"
	if c.PersistedSecret {
		secretMode = "persisted in settings"
	} else if c.GeneratedSecret {
		secretMode = "ephemeral"
	}

	pwSrc := "env (ADMIN_PASSWORD)"
	if c.AdminPasswordHash != "" {
		pwSrc = "persisted hash"
		if c.GeneratedAdminPassword {
			pwSrc = "auto-generated"
		}
	}

	dbMode := "Local JSON"
	if c.settingsBackend != nil {
		dbMode = "PostgreSQL"
		if strings.Contains(strings.ToLower(c.DatabaseURL), "sslmode=require") ||
			strings.Contains(strings.ToLower(c.DatabaseURL), "sslmode=verify") {
			dbMode = "PostgreSQL (SSL)"
		}
	} else if c.DatabaseURL != "" {
		dbMode = "PostgreSQL (disconnected)"
	}

	return BootSummary{
		APIID:               c.APIID,
		APIHashMasked:       maskMiddle(c.APIHash),
		BotTokenMasked:      maskMiddle(c.BotToken),
		LogChannel:          c.LogChannel,
		MultiTokenCount:     len(c.MultiTokens),
		TGFilePoolSize:      c.TGFilePoolSize,
		Port:                c.Port,
		BotMode:             c.effectiveBotModeLocked(),
		StreamAppOnly:       c.StreamAppOnly,
		NodeKey:             c.nodeKeyLocked(),
		MainBaseURL:         c.MainBaseURL,
		DatabaseMode:        dbMode,
		SessionDir:          c.SessionDir,
		DataDir:             c.DataDir,
		SecretMode:          secretMode,
		SecretFingerprint:   c.SecretFingerprint(),
		AdminUser:           c.AdminUser,
		AdminPasswordSource: pwSrc,
		AdminPath:           c.effectiveAdminPathLocked(),
		AdminStealth:        c.AdminStealth,
	}
}

// RenderEnvExport builds a safe non-secret .env block of all runtime settings (for Koyeb/VPS sync).
func (c *Config) RenderEnvExport() string {
	rt := c.SnapshotRuntime()
	var sb strings.Builder
	fmt.Fprintf(&sb, "BASE_URL=%s\n", rt.BaseURL)
	fmt.Fprintf(&sb, "LINK_TTL=%s\n", rt.LinkTTL)
	fmt.Fprintf(&sb, "STREAM_PREFETCH_CHUNKS=%d\n", rt.StreamPrefetchChunks)
	fmt.Fprintf(&sb, "STREAM_STRIPE_BOTS=%d\n", rt.StreamStripeBots)
	fmt.Fprintf(&sb, "MAX_CONCURRENT_STREAMS=%d\n", rt.MaxConcurrentStreams)
	fmt.Fprintf(&sb, "MAX_STREAMS_PER_IP=%d\n", rt.MaxStreamsPerIP)
	fmt.Fprintf(&sb, "CHUNK_CACHE_MB=%d\n", rt.ChunkCacheMB)
	fmt.Fprintf(&sb, "USER_RATE_LIMIT_PER_MIN=%d\n", rt.UserRateLimitPerMin)
	fmt.Fprintf(&sb, "LOG_DROP_AUTHOR=%t\n", rt.LogDropAuthor)
	fmt.Fprintf(&sb, "LOG_LEVEL=%s\n", rt.LogLevel)
	fmt.Fprintf(&sb, "OWNER_IDS=%s\n", joinInt64s(rt.OwnerIDs))
	fmt.Fprintf(&sb, "ALLOWED_USERS=%s\n", joinInt64s(rt.AllowedUsers))
	fmt.Fprintf(&sb, "BANNED_USERS=%s\n", joinInt64s(rt.BannedUsers))
	fmt.Fprintf(&sb, "BRAND_NAME=%s\n", rt.BrandName)
	fmt.Fprintf(&sb, "ENABLE_WATCH_PLAYER=%t\n", rt.EnableWatchPlayer)
	fmt.Fprintf(&sb, "ENABLE_BATCH_LINKS=%t\n", rt.EnableBatchLinks)
	fmt.Fprintf(&sb, "MAINTENANCE_MODE=%t\n", rt.MaintenanceMode)
	fmt.Fprintf(&sb, "WORKER_NODES=%s\n", strings.Join(rt.WorkerNodes, ","))
	fmt.Fprintf(&sb, "STREAM_WORKER_NODES=%s\n", strings.Join(rt.StreamWorkerNodes, ","))
	fmt.Fprintf(&sb, "STREAM_OVERFLOW_PCT=%d\n", rt.StreamOverflowPct)
	fmt.Fprintf(&sb, "WORKER_ROUTING_MODE=%s\n", rt.WorkerRoutingMode)
	fmt.Fprintf(&sb, "WORKER_INCLUDE_SELF=%t\n", rt.WorkerIncludeSelf)
	fmt.Fprintf(&sb, "KEEPALIVE_ENABLED=%t\n", rt.KeepAliveEnabled)
	fmt.Fprintf(&sb, "KEEPALIVE_INTERVAL_SEC=%d\n", rt.KeepAliveIntervalSec)
	fmt.Fprintf(&sb, "KEEPALIVE_INCLUDE_WORKERS=%t\n", rt.KeepAliveIncludeWorkers)
	fmt.Fprintf(&sb, "KEEPALIVE_URLS=%s\n", strings.Join(rt.KeepAliveURLs, ","))
	fmt.Fprintf(&sb, "ENABLE_APP_SIGNUP=%t\n", rt.EnableAppSignup)
	fmt.Fprintf(&sb, "DUPLICATE_EDITION_POLICY=%s\n", rt.DuplicateEditionPolicy)
	fmt.Fprintf(&sb, "AUTO_DELETE_DUPLICATES=%t\n", rt.AutoDeleteDuplicates)
	fmt.Fprintf(&sb, "ADMIN_PATH=%s\n", rt.AdminPath)
	fmt.Fprintf(&sb, "ADMIN_STEALTH=%t\n", rt.AdminStealth)
	if rt.AppVersion != "" {
		fmt.Fprintf(&sb, "APP_VERSION=%s\n", rt.AppVersion)
	}
	if rt.AppAPKMsgID > 0 {
		fmt.Fprintf(&sb, "APP_APK_MSG_ID=%d\n", rt.AppAPKMsgID)
	}
	if rt.AppAPKURL != "" {
		fmt.Fprintf(&sb, "APP_APK_URL=%s\n", rt.AppAPKURL)
	}
	return sb.String()
}

// NormalizeAdminPath validates and canonicalizes a custom admin route prefix (e.g. "/ops").
func NormalizeAdminPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return DefaultAdminPath, nil
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	p = strings.TrimRight(p, "/")
	if p == "" || p == "/" {
		return "", errors.New("admin_path cannot be root '/'")
	}
	if len(p) > 64 {
		return "", errors.New("admin_path must be at most 64 characters")
	}
	for i, r := range p {
		if i == 0 {
			continue
		}
		valid := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '/'
		if !valid {
			return "", fmt.Errorf("admin_path contains invalid character %q", r)
		}
	}
	lower := strings.ToLower(p)
	reserved := []string{"/dl", "/stream", "/watch", "/meta", "/api", "/sso", "/health", "/healthz", "/app", "/download", "/admin"}
	for _, r := range reserved {
		if lower == r || strings.HasPrefix(lower, r+"/") {
			return "", fmt.Errorf("admin_path %q is reserved", p)
		}
	}
	return p, nil
}

func (c *Config) effectiveBotModeLocked() string {
	if strings.EqualFold(c.BotMode, "worker") {
		return "worker"
	}
	return "full"
}

// NormalizeWorkerNodes trims, validates HTTP/HTTPS scheme, strips trailing slashes, and deduplicates URLs.
func NormalizeWorkerNodes(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u == "" || (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func maskMiddle(v string) string {
	if len(v) <= 8 {
		if v == "" {
			return "(not set)"
		}
		return "****"
	}
	return v[:4] + "..." + v[len(v)-4:]
}

func setToSortedSlice(m map[int64]struct{}) []int64 {
	out := make([]int64, 0, len(m))
	for id := range m {
		if id != 0 {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sliceToSet(ids []int64) map[int64]struct{} {
	out := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id != 0 {
			out[id] = struct{}{}
		}
	}
	return out
}

func dedupeSorted(ids []int64) []int64 {
	return setToSortedSlice(sliceToSet(ids))
}

func joinInt64s(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func generatePassword(length int) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	out := make([]byte, length)
	for i, b := range raw {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := sha256.Sum256(append(salt, []byte(pw)...))
	return hex.EncodeToString(salt) + "$" + hex.EncodeToString(sum[:]), nil
}

func verifyPasswordHash(pw, encoded string) bool {
	parts := strings.SplitN(encoded, "$", 2)
	if len(parts) != 2 {
		return false
	}
	salt, err := hex.DecodeString(parts[0])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	got := sha256.Sum256(append(salt, []byte(pw)...))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}
