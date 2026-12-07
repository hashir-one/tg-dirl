package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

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
