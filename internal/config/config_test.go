package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPersistAndApplyRuntimePatch(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1001234567890")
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
	routing := "all"
	brand := "Aurora Stream"
	maint := true
	newPass := "s3cure-pass-99"
	updated, err := cfg.ApplyRuntimePatch(RuntimePatch{
		StreamPrefetchChunks: &prefetch,
		UserSessionRouting:   &routing,
		BrandName:            &brand,
		MaintenanceMode:      &maint,
		NewAdminPassword:     &newPass,
	})
	if err != nil {
		t.Fatalf("ApplyRuntimePatch failed: %v", err)
	}
	if updated.StreamPrefetchChunks != 8 || updated.UserSessionRouting != "all" || updated.BrandName != "Aurora Stream" || !updated.MaintenanceMode {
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
	if cfg2.GetStreamPrefetchChunks() != 8 || cfg2.GetUserSessionRouting() != "all" || !cfg2.IsUserBanned(9999) {
		t.Fatalf("persisted overrides lost on reload: prefetch=%d routing=%s", cfg2.GetStreamPrefetchChunks(), cfg2.GetUserSessionRouting())
	}
	if !cfg2.VerifyAdminCredentials("admin", "s3cure-pass-99") {
		t.Fatalf("persisted admin password failed after reload")
	}

	if _, err := os.Stat(filepath.Join(tmpDir, settingsFileName)); err != nil {
		t.Fatalf("expected settings.json on disk: %v", err)
	}

	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("BOT_MODE", "worker")
	t.Setenv("WORKER_NODES", "https://w1.koyeb.app/, https://w2.koyeb.app")
	t.Setenv("WORKER_ROUTING_MODE", "redirect")
	cfgWorker, err := Load("")
	if err != nil {
		t.Fatalf("worker mode Load failed: %v", err)
	}
	if !cfgWorker.IsWorkerMode() {
		t.Fatalf("expected IsWorkerMode=true")
	}
	if len(cfgWorker.GetWorkerNodes()) != 2 || cfgWorker.GetWorkerNodes()[0] != "https://w1.koyeb.app" {
		t.Fatalf("unexpected normalized worker nodes: %v", cfgWorker.GetWorkerNodes())
	}

	// Persisted extra user sessions from Web OTP must reload across restarts without appearing in env export.
	if err := cfgWorker.AddPersistedUserSession("dummy-web-otp-session-abc"); err != nil {
		t.Fatalf("AddPersistedUserSession failed: %v", err)
	}
	if strings.Contains(cfgWorker.RenderEnvExport(), "dummy-web-otp-session-abc") {
		t.Fatalf("RenderEnvExport leaked secret user session string")
	}
	cfgWorkerReload, err := Load("")
	if err != nil {
		t.Fatalf("worker reload failed: %v", err)
	}
	found := false
	for _, s := range cfgWorkerReload.UserSessionStrings {
		if s == "dummy-web-otp-session-abc" {
			found = true
		}
	}
	if !found {
		t.Fatalf("persisted extra user session missing on reload: %v", cfgWorkerReload.UserSessionStrings)
	}
}

func TestKeepAliveDefaultsPatchAndLegacySettingsMigration(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1001234567890")
	t.Setenv("BOT_MODE", "full")
	t.Setenv("BASE_URL", "https://main.example")
	t.Setenv("WORKER_NODES", "https://w1.example/,https://main.example")
	t.Setenv("KEEPALIVE_URLS", "https://extra.example/health,https://w1.example")

	// Simulate an older persisted settings.json with keepalive_* fields absent (0 / false).
	legacy := `{"version":1,"runtime":{"base_url":"https://main.example","worker_nodes":["https://w1.example"],"worker_routing_mode":"mirror"}}`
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
}
