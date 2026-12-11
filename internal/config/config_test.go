package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memSettingsBackend struct {
	data map[string][]byte
}

func (m *memSettingsBackend) LoadSettingsPayload(_ context.Context, nodeKey string) ([]byte, error) {
	if raw, ok := m.data[nodeKey]; ok {
		cp := make([]byte, len(raw))
		copy(cp, raw)
		return cp, nil
	}
	return nil, nil
}

func (m *memSettingsBackend) SaveSettingsPayload(_ context.Context, nodeKey string, payload []byte) error {
	if m.data == nil {
		m.data = make(map[string][]byte)
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	m.data[nodeKey] = cp
	return nil
}

func TestLoadPersistAndApplyRuntimePatch(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("OWNER_IDS", "2139560486")
	t.Setenv("SECRET_KEY", "")
	t.Setenv("ADMIN_PASSWORD", "")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.GeneratedAdminPassword || cfg.InitialAdminPassword == "" {
		t.Fatalf("expected auto-generated initial admin password")
	}
	if !cfg.VerifyAdminCredentials("admin", cfg.InitialAdminPassword) {
		t.Fatalf("VerifyAdminCredentials failed for generated password")
	}
	if cfg.VerifyAdminCredentials("admin", "wrong") {
		t.Fatalf("VerifyAdminCredentials accepted wrong password")
	}
	if !cfg.PersistedSecret || len(cfg.SecretKey) != 32 {
		t.Fatalf("expected persisted auto-generated secret key, got len=%d", len(cfg.SecretKey))
	}

	prefetch := 8
	brand := "Aurora Stream"
	maint := true
	newPass := "s3cure-pass-99"
	updated, err := cfg.ApplyRuntimePatch(RuntimePatch{
		StreamPrefetchChunks: &prefetch,
		BrandName:            &brand,
		MaintenanceMode:      &maint,
		NewAdminPassword:     &newPass,
	})
	if err != nil {
		t.Fatalf("ApplyRuntimePatch failed: %v", err)
	}
	if updated.StreamPrefetchChunks != 8 || updated.BrandName != "Aurora Stream" || !updated.MaintenanceMode {
		t.Fatalf("unexpected updated snapshot: %+v", updated)
	}
	if !cfg.VerifyAdminCredentials("admin", "s3cure-pass-99") {
		t.Fatalf("expected updated password to verify")
	}

	if err := cfg.BanUser(9999, true); err != nil {
		t.Fatalf("BanUser failed: %v", err)
	}
	if !cfg.IsUserBanned(9999) || cfg.IsUserAllowed(9999) {
		t.Fatalf("expected user 9999 to be banned")
	}
	if err := cfg.BanUser(2139560486, true); err == nil {
		t.Fatalf("expected error banning owner")
	}

	// Reload from disk and verify persistence across restarts.
	cfg2, err := Load("")
	if err != nil {
		t.Fatalf("second Load failed: %v", err)
	}
	if cfg2.GetStreamPrefetchChunks() != 8 || !cfg2.IsUserBanned(9999) {
		t.Fatalf("persisted overrides lost on reload: prefetch=%d", cfg2.GetStreamPrefetchChunks())
	}
	if !cfg2.VerifyAdminCredentials("admin", "s3cure-pass-99") {
		t.Fatalf("persisted admin password failed after reload")
	}

	if _, err := os.Stat(filepath.Join(tmpDir, settingsFileName)); err != nil {
		t.Fatalf("expected settings.json on disk: %v", err)
	}

	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("BOT_MODE", "worker")
	t.Setenv("BASE_URL", "https://files.hxdev.in")
	t.Setenv("WORKER_NODES", "https://w1.koyeb.app/, https://w2.koyeb.app")
	t.Setenv("WORKER_ROUTING_MODE", "split")
	cfgWorker, err := Load("")
	if err != nil {
		t.Fatalf("worker mode Load failed: %v", err)
	}
	if !cfgWorker.IsWorkerMode() || cfgWorker.NodeKey() != "files.hxdev.in" {
		t.Fatalf("unexpected worker metadata: workerMode=%v nodeKey=%q", cfgWorker.IsWorkerMode(), cfgWorker.NodeKey())
	}
	if len(cfgWorker.GetWorkerNodes()) != 2 || cfgWorker.GetWorkerNodes()[0] != "https://w1.koyeb.app" {
		t.Fatalf("unexpected normalized worker nodes: %v", cfgWorker.GetWorkerNodes())
	}

	// Attach remote SettingsBackend (simulating PostgreSQL) and verify ephemeral container recovery.
	backend := &memSettingsBackend{}
	if err := cfgWorker.AttachSettingsBackend(context.Background(), backend); err != nil {
		t.Fatalf("AttachSettingsBackend failed: %v", err)
	}
	p2 := 2
	wBrand := "Koyeb Node Synced"
	if _, err := cfgWorker.ApplyRuntimePatch(RuntimePatch{
		StreamPrefetchChunks: &p2,
		BrandName:            &wBrand,
	}); err != nil {
		t.Fatalf("ApplyRuntimePatch with backend failed: %v", err)
	}
	if strings.Contains(cfgWorker.RenderEnvExport(), "USER_SESSION") {
		t.Fatalf("unexpected legacy USER_SESSION in env export")
	}

	// Simulate fresh Koyeb container (empty DATA_DIR) restoring settings from PostgreSQL.
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("STREAM_PREFETCH_CHUNKS", "4")
	t.Setenv("BRAND_NAME", "ResetName")
	cfgFresh, err := Load("")
	if err != nil {
		t.Fatalf("fresh Load failed: %v", err)
	}
	if err := cfgFresh.AttachSettingsBackend(context.Background(), backend); err != nil {
		t.Fatalf("AttachSettingsBackend on fresh container failed: %v", err)
	}
	if cfgFresh.GetStreamPrefetchChunks() != 2 || cfgFresh.GetBrandName() != "Koyeb Node Synced" {
		t.Fatalf("expected backend sync to restore prefetch=2 & brand, got prefetch=%d brand=%q", cfgFresh.GetStreamPrefetchChunks(), cfgFresh.GetBrandName())
	}
}

func TestKeepAliveDefaultsPatchAndLegacySettingsMigration(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("BOT_MODE", "full")
	t.Setenv("BASE_URL", "https://main.example")
	t.Setenv("WORKER_NODES", "https://w1.example/,https://main.example")
	t.Setenv("KEEPALIVE_URLS", "https://extra.example/health,https://w1.example")

	// Simulate an older persisted settings.json containing legacy >2GB fields alongside missing keepalive_*.
	legacy := `{"version":1,"runtime":{"base_url":"https://main.example","user_session_routing":"above_2gb","large_file_threshold_bytes":2097152000,"worker_nodes":["https://w1.example"],"worker_routing_mode":"mirror"}}`
	if err := os.WriteFile(filepath.Join(tmpDir, "settings.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	enabled, interval, includeWorkers, extra := cfg.GetKeepAliveConfig()
	if !enabled || interval != 240 || !includeWorkers || len(extra) != 2 {
		t.Fatalf("expected migrated keep-alive defaults, got enabled=%v interval=%d includeWorkers=%v extra=%v", enabled, interval, includeWorkers, extra)
	}
	targets := cfg.GetKeepAliveTargets()
	if len(targets) != 2 || targets[0] != "https://w1.example" || targets[1] != "https://extra.example/health" {
		t.Fatalf("unexpected deduped keep-alive targets: %v", targets)
	}

	dis := false
	newInterval := 120
	if _, err := cfg.ApplyRuntimePatch(RuntimePatch{
		KeepAliveEnabled:     &dis,
		KeepAliveIntervalSec: &newInterval,
	}); err != nil {
		t.Fatalf("ApplyRuntimePatch keep-alive failed: %v", err)
	}

	reloaded, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	en2, iv2, _, _ := reloaded.GetKeepAliveConfig()
	if en2 || iv2 != 120 {
		t.Fatalf("expected explicit disable + 120s to persist across restart, got enabled=%v interval=%d", en2, iv2)
	}
	if reloaded.GetAdminPath() != DefaultAdminPath || !reloaded.IsAdminStealth() {
		t.Fatalf("expected legacy migration to default admin_path=%q stealth=true, got path=%q stealth=%v", DefaultAdminPath, reloaded.GetAdminPath(), reloaded.IsAdminStealth())
	}
}

func TestAdminPathStealthAndAppReleaseConfig(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("ADMIN_PATH", "hx-console/")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.GetAdminPath() != "/hx-console" || !cfg.IsAdminStealth() {
		t.Fatalf("unexpected admin defaults: path=%q stealth=%v", cfg.GetAdminPath(), cfg.IsAdminStealth())
	}

	// Reserved paths must fail normalization.
	for _, bad := range []string{"/", "/admin", "/admin/sub", "/dl", "/api", "/sso", "/download", "/bad path!"} {
		if _, err := NormalizeAdminPath(bad); err == nil {
			t.Fatalf("expected NormalizeAdminPath(%q) to fail", bad)
		}
	}

	newPath := "/vault-ops/"
	stealthOff := false
	ver := "1.2.0"
	msgID := 777
	sha := "abcdef123456"
	size := int64(28_000_000)
	if _, err := cfg.ApplyRuntimePatch(RuntimePatch{
		AdminPath:    &newPath,
		AdminStealth: &stealthOff,
		AppVersion:   &ver,
		AppAPKMsgID:  &msgID,
		AppAPKSHA256: &sha,
		AppAPKSize:   &size,
	}); err != nil {
		t.Fatalf("ApplyRuntimePatch failed: %v", err)
	}

	reloaded, err := Load("")
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.GetAdminPath() != "/vault-ops" || reloaded.IsAdminStealth() {
		t.Fatalf("persisted admin config mismatch: path=%q stealth=%v", reloaded.GetAdminPath(), reloaded.IsAdminStealth())
	}
	app := reloaded.GetAppReleaseInfo()
	if app.Version != "1.2.0" || app.MsgID != 777 || app.SHA256 != "abcdef123456" || app.Size != 28_000_000 {
		t.Fatalf("persisted app release mismatch: %+v", app)
	}
}

func TestTieredStreamWorkerConfigAndPatchPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("BOT_MODE", "worker")
	t.Setenv("STREAM_APP_ONLY", "true")
	t.Setenv("STREAM_WORKER_NODES", "https://node3.hxdev.in/, https://main.example")
	t.Setenv("WORKER_NODES", "https://w1.koyeb.app,https://node3.hxdev.in")
	t.Setenv("STREAM_OVERFLOW_PCT", "80")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.IsStreamAppOnly() {
		t.Fatalf("expected StreamAppOnly=true")
	}
	if cfg.GetStreamOverflowPct() != 80 {
		t.Fatalf("expected overflow=80, got %d", cfg.GetStreamOverflowPct())
	}
	if sNodes := cfg.GetStreamWorkerNodes(); len(sNodes) != 2 || sNodes[0] != "https://node3.hxdev.in" {
		t.Fatalf("unexpected StreamWorkerNodes: %v", sNodes)
	}

	nextNodes := []string{"https://node3.hxdev.in/", "https://node4.hxdev.in"}
	nextPct := 88
	if _, err := cfg.ApplyRuntimePatch(RuntimePatch{
		StreamWorkerNodes: &nextNodes,
		StreamOverflowPct: &nextPct,
	}); err != nil {
		t.Fatalf("ApplyRuntimePatch failed: %v", err)
	}

	reloaded, err := Load("")
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.GetStreamOverflowPct() != 88 || len(reloaded.GetStreamWorkerNodes()) != 2 {
		t.Fatalf("expected persisted tiered cluster settings, got pct=%d nodes=%v", reloaded.GetStreamOverflowPct(), reloaded.GetStreamWorkerNodes())
	}
	targets := reloaded.GetKeepAliveTargets()
	if len(targets) < 3 {
		t.Fatalf("expected keep-alive targets to cover Tier-1 + Tier-2 nodes, got %v", targets)
	}
}

func TestMainBaseURLAndStreamStripeBotsConfig(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("BOT_MODE", "worker")
	t.Setenv("MAIN_BASE_URL", "https://oracle.hxdev.in/")
	t.Setenv("MAX_CONCURRENT_STREAMS", "32")
	t.Setenv("CHUNK_CACHE_MB", "16")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.GetMainBaseURL() != "https://oracle.hxdev.in" {
		t.Fatalf("unexpected MainBaseURL: %q", cfg.GetMainBaseURL())
	}
	if cfg.GetStreamStripeBots() != 0 || cfg.GetEffectiveStreamStripeBots() != 2 {
		t.Fatalf("expected auto stripe=2 on <=512MB profile, got raw=%d eff=%d", cfg.GetStreamStripeBots(), cfg.GetEffectiveStreamStripeBots())
	}

	// Explicit patch to 4 bots overrides auto cleanly and persists.
	four := 4
	if _, err := cfg.ApplyRuntimePatch(RuntimePatch{StreamStripeBots: &four}); err != nil {
		t.Fatalf("ApplyRuntimePatch stream_stripe_bots failed: %v", err)
	}
	reloaded, err := Load("")
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.GetEffectiveStreamStripeBots() != 4 {
		t.Fatalf("expected persisted stripe bots=4, got %d", reloaded.GetEffectiveStreamStripeBots())
	}

	// Resetting to 0 on 2GB node auto-selects 3.
	vpsCfg := &Config{MaxConcurrentStreams: 48, ChunkCacheMB: 128}
	if vpsCfg.GetEffectiveStreamStripeBots() != 3 {
		t.Fatalf("expected auto stripe=3 on 2GB profile, got %d", vpsCfg.GetEffectiveStreamStripeBots())
	}
}
