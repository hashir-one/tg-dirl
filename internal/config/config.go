package config

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Config holds all runtime settings for the tg-dirl bot and streaming server.
// Exported struct fields preserve compatibility with direct struct-literal tests;
// production callers should read mutable settings via the thread-safe Get*/Is* accessors.
type Config struct {
	mu sync.RWMutex

	// Env-level bootstrap configuration (read at startup)
	EnvFilePath     string
	APIID           int
	APIHash         string
	BotToken        string
	MultiTokens     []string
	LogChannel      string
	Port            string
	BotMode         string // "full" (default) or "worker"
	StreamAppOnly   bool   // Dedicated app-stream worker: rejects /dl/, metalink, and non-AuroraPlay UA
	NodeID          string
	MainBaseURL     string // Optional Main server URL for real-time worker push heartbeats
	DatabaseURL     string
	SessionDir      string
	DataDir         string
	TGFilePoolSize  int
	SecretKey       []byte
	GeneratedSecret bool
	PersistedSecret bool

	// Admin credentials (optional env override; defaults/persisted hash in settings.json / DB)
	AdminUser              string
	AdminPassword          string
	AdminPasswordHash      string
	GeneratedAdminPassword bool
	InitialAdminPassword   string
	AdminPath              string
	AdminStealth           bool

	// AuroraPlay catalog & mobile app configuration
	TMDBAPIKey             string
	AppAccessKey           string
	EnableAppSignup        bool
	DuplicateEditionPolicy string // "keep_best" (default) or "keep_all_versions"
	AutoDeleteDuplicates   bool

	// AuroraPlay Android app release & APK delivery configuration
	AppVersion      string
	AppAPKMsgID     int
	AppAPKURL       string
	AppAPKFileName  string
	AppAPKSize      int64
	AppAPKSHA256    string
	AppReleaseNotes string

	// Hot-editable runtime settings (persisted to <DataDir>/settings.json and/or PostgreSQL)
	LogDropAuthor              bool
	OwnerIDs                   map[int64]struct{}
	AllowedUsers               map[int64]struct{}
	BannedUsers                map[int64]struct{}
	UserRateLimitPerMn         int
	BaseURL                    string
	LinkTTL                    time.Duration
	StreamPrefetchChunks       int
	StreamStripeBots           int // 0=auto (2 on <=512MB, 3 on 2GB+ VPS), or explicit 1..8 bots striped per stream
	MaxInflightChunksPerWorker int64
	MaxConcurrentStreams       int
	MaxStreamsPerIP            int
	ChunkCacheMB               int
	LogLevel                   string
	AtomicLogLevel             zap.AtomicLevel
	hasAtomicLevel             bool
	BrandName                  string
	EnableWatchPlayer          bool
	EnableBatchLinks           bool
	MaintenanceMode            bool
	WorkerNodes                []string
	StreamWorkerNodes          []string
	StreamOverflowPct          int
	WorkerRoutingMode          string // "mirror" (default), "redirect", "split", or "off"
	WorkerIncludeSelf          bool
	KeepAliveEnabled           bool
	KeepAliveIntervalSec       int
	KeepAliveIncludeWorkers    bool
	KeepAliveURLs              []string

	// Baseline snapshot captured from env/.env before persisted settings overlay
	envDefaults     *RuntimeSettings
	settingsBackend SettingsBackend
}

// LoadDotEnv loads key=value pairs from path if it exists without overwriting
// environment variables already set in the process environment.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}

// Load reads configuration from the environment (optionally preloading .env).
func Load(envFile string) (*Config, error) {
	if envFile != "" {
		if err := LoadDotEnv(envFile); err != nil {
			return nil, fmt.Errorf("load env file %s: %w", envFile, err)
		}
	}

	cfg := &Config{
		EnvFilePath:                envFile,
		APIHash:                    strings.TrimSpace(os.Getenv("API_HASH")),
		BotToken:                   strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		LogChannel:                 strings.TrimSpace(os.Getenv("LOG_CHANNEL")),
		LogDropAuthor:              getEnvBool("LOG_DROP_AUTHOR", false),
		Port:                       strings.TrimSpace(getEnvDefault("PORT", "8080")),
		BotMode:                    strings.ToLower(getEnvDefault("BOT_MODE", "full")),
		StreamAppOnly:              getEnvBool("STREAM_APP_ONLY", false),
		NodeID:                     strings.TrimSpace(os.Getenv("NODE_ID")),
		MainBaseURL:                normalizeSingleURL(os.Getenv("MAIN_BASE_URL")),
		DatabaseURL:                strings.TrimSpace(os.Getenv("DATABASE_URL")),
		SessionDir:                 strings.TrimSpace(os.Getenv("SESSION_DIR")),
		DataDir:                    strings.TrimSpace(os.Getenv("DATA_DIR")),
		AdminUser:                  getEnvDefault("ADMIN_USER", "admin"),
		AdminPassword:              strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")),
		AdminPath:                  strings.TrimSpace(os.Getenv("ADMIN_PATH")),
		AdminStealth:               getEnvBool("ADMIN_STEALTH", true),
		TMDBAPIKey:                 strings.TrimSpace(os.Getenv("TMDB_API_KEY")),
		AppAccessKey:               strings.TrimSpace(os.Getenv("APP_ACCESS_KEY")),
		EnableAppSignup:            getEnvBool("ENABLE_APP_SIGNUP", true),
		DuplicateEditionPolicy:     strings.ToLower(getEnvDefault("DUPLICATE_EDITION_POLICY", "keep_best")),
		AutoDeleteDuplicates:       getEnvBool("AUTO_DELETE_DUPLICATES", false),
		AppVersion:                 getEnvDefault("APP_VERSION", "1.0.0"),
		AppAPKMsgID:                getEnvInt("APP_APK_MSG_ID", 0),
		AppAPKURL:                  strings.TrimSpace(os.Getenv("APP_APK_URL")),
		AppAPKFileName:             getEnvDefault("APP_APK_FILENAME", "AuroraPlay.apk"),
		AppReleaseNotes:            strings.TrimSpace(os.Getenv("APP_RELEASE_NOTES")),
		TGFilePoolSize:             getEnvInt("TG_FILE_POOL_SIZE", 4),
		StreamPrefetchChunks:       getEnvInt("STREAM_PREFETCH_CHUNKS", 4),
		StreamStripeBots:           clampStripeBotsEnv(getEnvInt("STREAM_STRIPE_BOTS", 0)),
		MaxInflightChunksPerWorker: getEnvInt64("MAX_INFLIGHT_CHUNKS_PER_WORKER", 16),
		MaxConcurrentStreams:       getEnvInt("MAX_CONCURRENT_STREAMS", 64),
		MaxStreamsPerIP:            getEnvInt("MAX_STREAMS_PER_IP", 32),
		ChunkCacheMB:               getEnvInt("CHUNK_CACHE_MB", 32),
		UserRateLimitPerMn:         getEnvInt("USER_RATE_LIMIT_PER_MIN", 15),
		LogLevel:                   strings.ToLower(getEnvDefault("LOG_LEVEL", "info")),
		BrandName:                  getEnvDefault("BRAND_NAME", "tg-dirl"),
		EnableWatchPlayer:          getEnvBool("ENABLE_WATCH_PLAYER", true),
		EnableBatchLinks:           getEnvBool("ENABLE_BATCH_LINKS", true),
		MaintenanceMode:            getEnvBool("MAINTENANCE_MODE", false),
		WorkerNodes:                NormalizeWorkerNodes(splitList(os.Getenv("WORKER_NODES"))),
		StreamWorkerNodes:          NormalizeWorkerNodes(splitList(os.Getenv("STREAM_WORKER_NODES"))),
		StreamOverflowPct:          clampInt(getEnvInt("STREAM_OVERFLOW_PCT", 85), 10, 100),
		WorkerRoutingMode:          strings.ToLower(getEnvDefault("WORKER_ROUTING_MODE", "mirror")),
		WorkerIncludeSelf:          getEnvBool("WORKER_INCLUDE_SELF", false),
		KeepAliveIntervalSec:       getEnvInt("KEEPALIVE_INTERVAL_SEC", 240),
		KeepAliveIncludeWorkers:    getEnvBool("KEEPALIVE_INCLUDE_WORKERS", true),
		KeepAliveURLs:              NormalizeWorkerNodes(splitList(os.Getenv("KEEPALIVE_URLS"))),
	}
	cfg.KeepAliveEnabled = getEnvBool("KEEPALIVE_ENABLED", !strings.EqualFold(cfg.BotMode, "worker"))

	if rawID := strings.TrimSpace(os.Getenv("API_ID")); rawID != "" {
		id, err := strconv.Atoi(rawID)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid API_ID %q", rawID)
		}
		cfg.APIID = id
	}

	cfg.MultiTokens = collectMultiTokens(cfg.BotToken)

	owners, err := parseIDSet(os.Getenv("OWNER_IDS"))
	if err != nil {
		return nil, fmt.Errorf("invalid OWNER_IDS: %w", err)
	}
	cfg.OwnerIDs = owners

	allowed, err := parseIDSet(os.Getenv("ALLOWED_USERS"))
	if err != nil {
		return nil, fmt.Errorf("invalid ALLOWED_USERS: %w", err)
	}
	cfg.AllowedUsers = allowed

	banned, err := parseIDSet(os.Getenv("BANNED_USERS"))
	if err != nil {
		return nil, fmt.Errorf("invalid BANNED_USERS: %w", err)
	}
	cfg.BannedUsers = banned

	if rawTTL := strings.TrimSpace(os.Getenv("LINK_TTL")); rawTTL != "" && rawTTL != "0" {
		ttl, err := time.ParseDuration(rawTTL)
		if err != nil || ttl < 0 {
			return nil, fmt.Errorf("invalid LINK_TTL %q: %w", rawTTL, err)
		}
		cfg.LinkTTL = ttl
	}

	baseURL := strings.TrimSpace(os.Getenv("BASE_URL"))
	if baseURL == "" {
		if koyebDomain := strings.TrimSpace(os.Getenv("KOYEB_PUBLIC_DOMAIN")); koyebDomain != "" {
			baseURL = "https://" + strings.TrimPrefix(strings.TrimPrefix(koyebDomain, "https://"), "http://")
		} else {
			baseURL = "http://localhost:" + cfg.Port
		}
	}
	cfg.BaseURL = strings.TrimRight(baseURL, "/")

	secret := strings.TrimSpace(os.Getenv("SECRET_KEY"))
	if secret != "" {
		cfg.SecretKey = []byte(secret)
	}

	if cfg.BotMode != "full" && cfg.BotMode != "worker" {
		return nil, fmt.Errorf("invalid BOT_MODE %q (expected full or worker)", cfg.BotMode)
	}
	if cfg.WorkerRoutingMode != "mirror" && cfg.WorkerRoutingMode != "redirect" && cfg.WorkerRoutingMode != "split" && cfg.WorkerRoutingMode != "off" {
		return nil, fmt.Errorf("invalid WORKER_ROUTING_MODE %q (expected mirror, redirect, split, or off)", cfg.WorkerRoutingMode)
	}
	if cfg.DuplicateEditionPolicy != "keep_best" && cfg.DuplicateEditionPolicy != "keep_all_versions" {
		cfg.DuplicateEditionPolicy = "keep_best"
	}
	if cfg.AdminPath == "" {
		cfg.AdminPath = DefaultAdminPath
	} else {
		normAdmin, err := NormalizeAdminPath(cfg.AdminPath)
		if err != nil {
			return nil, fmt.Errorf("invalid ADMIN_PATH %q: %w", cfg.AdminPath, err)
		}
		cfg.AdminPath = normAdmin
	}
	if cfg.AppAPKURL != "" && !strings.HasPrefix(cfg.AppAPKURL, "https://") && !strings.HasPrefix(cfg.AppAPKURL, "http://") {
		return nil, fmt.Errorf("invalid APP_APK_URL %q: must start with http:// or https://", cfg.AppAPKURL)
	}
	if cfg.TGFilePoolSize < 1 {
		cfg.TGFilePoolSize = 1
	}
	if cfg.StreamPrefetchChunks < 1 {
		cfg.StreamPrefetchChunks = 1
	}
	if cfg.MaxInflightChunksPerWorker < 1 {
		cfg.MaxInflightChunksPerWorker = 1
	}
	if cfg.MaxConcurrentStreams < 1 {
		cfg.MaxConcurrentStreams = 1
	}
	if cfg.MaxStreamsPerIP < 1 {
		cfg.MaxStreamsPerIP = 1
	}
	if cfg.KeepAliveIntervalSec < 30 {
		cfg.KeepAliveIntervalSec = 30
	} else if cfg.KeepAliveIntervalSec > 3600 {
		cfg.KeepAliveIntervalSec = 3600
	}

	cfg.AtomicLogLevel = zap.NewAtomicLevelAt(parseZapLevel(cfg.LogLevel))
	cfg.hasAtomicLevel = true
	envCopy := cfg.SnapshotRuntime()
	cfg.envDefaults = &envCopy

	if err := cfg.initDataDirAndPersistedState(secret == ""); err != nil {
		return nil, err
	}

	return cfg, nil
}

// ValidateServer ensures all credentials required to run the bot + HTTP server are present.
func (c *Config) ValidateServer() error {
	if c.APIID <= 0 {
		return errors.New("API_ID is required")
	}
	if c.APIHash == "" {
		return errors.New("API_HASH is required")
	}
	if c.BotToken == "" {
		return errors.New("BOT_TOKEN is required")
	}
	if c.LogChannel == "" {
		return errors.New("LOG_CHANNEL is required")
	}
	return nil
}

// ValidateAPICreds ensures API_ID and API_HASH are present (used by the login CLI).
func (c *Config) ValidateAPICreds() error {
	if c.APIID <= 0 {
		return errors.New("API_ID is required")
	}
	if c.APIHash == "" {
		return errors.New("API_HASH is required")
	}
	return nil
}

// SecretFingerprint returns a short non-sensitive identifier for logging.
func (c *Config) SecretFingerprint() string {
	if len(c.SecretKey) < 4 {
		return "short"
	}
	return hex.EncodeToString(c.SecretKey[:4])
}

func collectMultiTokens(primary string) []string {
	seen := map[string]struct{}{}
	if primary != "" {
		seen[primary] = struct{}{}
	}
	var out []string
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		if _, dup := seen[tok]; dup {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}

	for _, part := range splitList(os.Getenv("MULTI_TOKENS")) {
		add(part)
	}
	for i := 1; i <= 100; i++ {
		if v := os.Getenv("MULTI_TOKEN_" + strconv.Itoa(i)); v != "" {
			add(v)
		}
	}
	return out
}

func splitList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
	})
}

func parseIDSet(raw string) (map[int64]struct{}, error) {
	out := make(map[int64]struct{})
	for _, item := range splitList(raw) {
		id, err := strconv.ParseInt(item, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid user id %q: %w", item, err)
		}
		out[id] = struct{}{}
	}
	return out, nil
}

func getEnvDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func getEnvInt64(key string, def int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def
	}
	return v
}

func clampStripeBotsEnv(v int) int {
	if v <= 0 {
		return 0
	}
	if v > 8 {
		return 8
	}
	return v
}

func normalizeSingleURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" || (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) {
		return ""
	}
	return u
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func getEnvBool(key string, def bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if raw == "" {
		return def
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
