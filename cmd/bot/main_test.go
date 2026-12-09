package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
)

func TestRunAdminSSOCLI(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "123:testbot")
	t.Setenv("LOG_CHANNEL", "-1006006405126")
	t.Setenv("BASE_URL", "https://oracle.hxdev.in")
	t.Setenv("SECRET_KEY", "cli-sso-test-secret-key-32-bytes!")
	t.Setenv("DATABASE_URL", "")

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w

	runErr := runAdminSSO("", 5*time.Minute, "")
	_ = w.Close()
	os.Stdout = oldStdout

	outBytes, _ := io.ReadAll(r)
	_ = r.Close()
	if runErr != nil {
		t.Fatalf("runAdminSSO failed: %v", runErr)
	}

	line := strings.TrimSpace(string(outBytes))
	if !strings.HasPrefix(line, "https://oracle.hxdev.in/sso/") {
		t.Fatalf("unexpected CLI SSO output: %q", line)
	}
	tok := strings.TrimPrefix(line, "https://oracle.hxdev.in/sso/")
	signer := tgcrypto.NewSigner([]byte("cli-sso-test-secret-key-32-bytes!"))
	sub, nonce, _, vErr := signer.VerifyAdminSSO(tok)
	if vErr != nil || sub != "cli:vps" || len(nonce) != 32 {
		t.Fatalf("expected valid cli:vps dynamic SSO token, got sub=%q nonce=%q err=%v", sub, nonce, vErr)
	}
}

func TestRunHealthcheckCLI(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4 failed: %v", err)
	}
	var healthy atomic.Bool
	healthy.Store(true)

	srv := &httptest.Server{
		Listener: ln,
		Config: &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/healthz" {
					http.NotFound(w, r)
					return
				}
				if healthy.Load() {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"status":"ok","ready":true}`))
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}),
		},
	}
	srv.Start()

	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	t.Setenv("PORT", port)

	if code := runHealthcheck(); code != 0 {
		srv.Close()
		t.Fatalf("expected runHealthcheck=0 on 200 OK, got %d", code)
	}

	healthy.Store(false)
	if code := runHealthcheck(); code != 1 {
		srv.Close()
		t.Fatalf("expected runHealthcheck=1 on 503, got %d", code)
	}

	srv.Close()
	if code := runHealthcheck(); code != 1 {
		t.Fatalf("expected runHealthcheck=1 after server shutdown, got %d", code)
	}
}

func TestConfigLoadWorkerAndFullValidation(t *testing.T) {
	for _, mode := range []string{"full", "worker"} {
		t.Run("mode_"+mode, func(t *testing.T) {
			t.Setenv("DATA_DIR", t.TempDir())
			t.Setenv("API_ID", "123456")
			t.Setenv("API_HASH", "test-api-hash")
			t.Setenv("BOT_TOKEN", "123456:test-worker-token")
			t.Setenv("LOG_CHANNEL", "-1001234567890")
			t.Setenv("BOT_MODE", mode)
			t.Setenv("SECRET_KEY", "test-secret-key")
			t.Setenv("DATABASE_URL", "")

			cfg, err := config.Load("")
			if err != nil {
				t.Fatalf("config.Load failed in mode %s: %v", mode, err)
			}
			if err := cfg.ValidateServer(); err != nil {
				t.Fatalf("ValidateServer failed in mode %s: %v", mode, err)
			}
			if cfg.IsWorkerMode() != (mode == "worker") {
				t.Fatalf("expected IsWorkerMode=%v for mode=%s", mode == "worker", mode)
			}
		})
	}

	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("API_ID", "123456")
	t.Setenv("API_HASH", "test-api-hash")
	t.Setenv("BOT_TOKEN", "")
	t.Setenv("LOG_CHANNEL", "-1001234567890")
	cfgMissingBot, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load unexpected error: %v", err)
	}
	if err := cfgMissingBot.ValidateServer(); err == nil {
		t.Fatal("expected ValidateServer error when BOT_TOKEN is empty")
	}
}

