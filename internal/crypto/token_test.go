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
