package crypto

import (
	"strings"
	"testing"
	"time"
)

func TestSignerPermanentAndTamper(t *testing.T) {
	signer := NewSigner([]byte("super-secret-signing-key-32-bytes!"))

	tok, err := signer.Sign(429123, 0)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}

	gotID, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if gotID != 429123 {
		t.Fatalf("got msgID %d, want 429123", gotID)
	}

	// Tampering any character must fail verification.
	tampered := tok[:len(tok)-1] + map[bool]string{true: "A", false: "B"}[tok[len(tok)-1] != 'A']
	if _, err := signer.Verify(tampered); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for tampered token, got %v", err)
	}

	other := NewSigner([]byte("different-secret-key"))
	if _, err := other.Verify(tok); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken for wrong secret, got %v", err)
	}
}

func TestSignerExpiration(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer := NewSigner([]byte("secret-key"))
	signer.now = func() time.Time { return now }

	tok, err := signer.Sign(99, 10*time.Minute)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}

	id, err := signer.Verify(tok)
	if err != nil || id != 99 {
		t.Fatalf("expected valid token before TTL, got id=%d err=%v", id, err)
	}

	now = now.Add(11 * time.Minute)
	if _, err := signer.Verify(tok); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken after TTL, got %v", err)
	}
}

func TestSanitizeAndContentDisposition(t *testing.T) {
	if got := SanitizeFilename(`../../etc/evil"file.mkv`); got != `evil_file.mkv` {
		t.Fatalf("unexpected sanitized filename: %q", got)
	}
	if got := SanitizeFilename(""); got != "file.bin" {
		t.Fatalf("expected file.bin fallback, got %q", got)
	}

	cd := ContentDisposition("attachment", "movie (2026) 日本語.mkv")
	if !strings.HasPrefix(cd, `attachment; filename="movie (2026) ___.mkv"; filename*=UTF-8''`) {
		t.Fatalf("unexpected Content-Disposition: %s", cd)
	}
	if !strings.Contains(cd, "%E6%97%A5%E6%9C%AC%E8%AA%9E.mkv") {
		t.Fatalf("expected UTF-8 percent-encoded filename*, got %s", cd)
	}
}

func TestAdminSessionTokens(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer := NewSigner([]byte("admin-secret-key-bytes"))
	signer.now = func() time.Time { return now }

	tok, err := signer.SignAdminSession("owner:2139560486", 5*time.Minute)
	if err != nil {
		t.Fatalf("SignAdminSession failed: %v", err)
	}
	sub, err := signer.VerifyAdminSession(tok)
	if err != nil || sub != "owner:2139560486" {
		t.Fatalf("VerifyAdminSession got sub=%q err=%v", sub, err)
	}

	// File download tokens must never validate as admin tokens.
	dlTok, _ := signer.Sign(10, 5*time.Minute)
	if _, err := signer.VerifyAdminSession(dlTok); err != ErrInvalidToken {
		t.Fatalf("download token verified as admin token: %v", err)
	}

	now = now.Add(6 * time.Minute)
	if _, err := signer.VerifyAdminSession(tok); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken after expiry, got %v", err)
	}
}

func TestMultiChannelTokens(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer := NewSigner([]byte("multi-channel-secret-key"))
	signer.now = func() time.Time { return now }

	// ChannelID = 0 stays compact legacy token returning channelID 0
	legacyTok, err := signer.SignForChannel(0, 42, 0)
	if err != nil {
		t.Fatalf("SignForChannel legacy failed: %v", err)
	}
	ch0, id0, err := signer.VerifyWithChannel(legacyTok)
	if err != nil || ch0 != 0 || id0 != 42 {
		t.Fatalf("expected ch=0 id=42, got ch=%d id=%d err=%v", ch0, id0, err)
	}

	// Archive channel >0 encodes both channelID and msgID statelessly
	archTok, err := signer.SignForChannel(1987654321, 550258, 10*time.Minute)
	if err != nil {
		t.Fatalf("SignForChannel archive failed: %v", err)
	}
	ch1, id1, err := signer.VerifyWithChannel(archTok)
	if err != nil || ch1 != 1987654321 || id1 != 550258 {
		t.Fatalf("expected ch=1987654321 id=550258, got ch=%d id=%d err=%v", ch1, id1, err)
	}

	now = now.Add(11 * time.Minute)
	if _, _, err := signer.VerifyWithChannel(archTok); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken after expiry, got %v", err)
	}
}

func TestAppSessionTokensDomainSeparation(t *testing.T) {
	signer := NewSigner([]byte("app-secret-key-bytes"))
	appTok, err := signer.SignAppSession("app:admin", time.Hour)
	if err != nil {
		t.Fatalf("SignAppSession failed: %v", err)
	}
	sub, err := signer.VerifyAppSession(appTok)
	if err != nil || sub != "app:admin" {
		t.Fatalf("VerifyAppSession got sub=%q err=%v", sub, err)
	}
	if _, err := signer.VerifyAdminSession(appTok); err != ErrInvalidToken {
		t.Fatalf("app token accepted as admin token: %v", err)
	}
	adminTok, _ := signer.SignAdminSession("admin:admin", time.Hour)
	if _, err := signer.VerifyAppSession(adminTok); err != ErrInvalidToken {
		t.Fatalf("admin token accepted as app token: %v", err)
	}
}

func TestAdminDynamicSSOTokens(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer := NewSigner([]byte("sso-secret-key-bytes"))
	signer.now = func() time.Time { return now }

	t1, err := signer.SignAdminSSO("owner:2139560486", 5*time.Minute)
	if err != nil {
		t.Fatalf("SignAdminSSO 1 failed: %v", err)
	}
	t2, err := signer.SignAdminSSO("owner:2139560486", 5*time.Minute)
	if err != nil {
		t.Fatalf("SignAdminSSO 2 failed: %v", err)
	}
	if t1 == t2 {
		t.Fatalf("expected distinct random nonces per SignAdminSSO call")
	}

	sub, nonce, exp, err := signer.VerifyAdminSSO(t1)
	if err != nil || sub != "owner:2139560486" || len(nonce) != 32 || !exp.Equal(now.Add(5*time.Minute).UTC()) {
		t.Fatalf("unexpected VerifyAdminSSO result: sub=%q nonce=%q exp=%v err=%v", sub, nonce, exp, err)
	}

	// One-time SSO tokens must NOT validate directly as admin session cookies or app sessions.
	if _, err := signer.VerifyAdminSession(t1); err != ErrInvalidToken {
		t.Fatalf("SSO token accepted directly as session cookie: %v", err)
	}
	if _, err := signer.VerifyAppSession(t1); err != ErrInvalidToken {
		t.Fatalf("SSO token accepted as app session: %v", err)
	}
	// Legacy session token must not validate as dynamic SSO token.
	sessTok, _ := signer.SignAdminSession("owner:2139560486", 5*time.Minute)
	if _, _, _, err := signer.VerifyAdminSSO(sessTok); err != ErrInvalidToken {
		t.Fatalf("session cookie token accepted as dynamic SSO: %v", err)
	}

	now = now.Add(6 * time.Minute)
	if _, _, _, err := signer.VerifyAdminSSO(t1); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken after expiry, got %v", err)
	}
}

func TestClusterPayloadHMACSigningAndSkew(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer := NewSigner([]byte("cluster-secret-key-shared"))
	signer.now = func() time.Time { return now }

	body := []byte(`{"url":"https://node3.hxdev.in","bot_ready":10,"active_streams":3}`)
	sig := signer.SignClusterPayload(now.Unix(), body)
	if len(sig) != 64 {
		t.Fatalf("expected 64-char hex HMAC signature, got %q", sig)
	}
	if !signer.VerifyClusterPayload(now.Unix(), body, sig, 30*time.Second) {
		t.Fatal("expected valid fresh cluster heartbeat signature to pass")
	}
	// Wrong secret fails.
	other := NewSigner([]byte("different-secret"))
	other.now = signer.now
	if other.VerifyClusterPayload(now.Unix(), body, sig, 30*time.Second) {
		t.Fatal("expected mismatched secret to fail")
	}
	// Expired timestamp fails.
	if signer.VerifyClusterPayload(now.Unix()-45, body, sig, 30*time.Second) {
		t.Fatal("expected stale timestamp beyond maxSkew to fail")
	}
	// Tampered body fails.
	if signer.VerifyClusterPayload(now.Unix(), []byte(`{"url":"https://evil.test"}`), sig, 30*time.Second) {
		t.Fatal("expected tampered body to fail")
	}
}
