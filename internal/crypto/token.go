package crypto

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	tokenVersionPermanent    byte = 0x01
	tokenVersionExpiring     byte = 0x02
	tokenVersionAdminSession byte = 0x03
	tokenVersionAppSession   byte = 0x04
	tokenVersionChannel      byte = 0x05
	tokenVersionAdminSSO     byte = 0x06
	macSize                       = 16
	ssoNonceSize                  = 16
)

var (
	ErrInvalidToken = errors.New("invalid download token")
	ErrExpiredToken = errors.New("download token expired")
)

// Signer creates and verifies compact, stateless HMAC-SHA256 tokens referencing
// a message ID in the configured Telegram LOG_CHANNEL.
type Signer struct {
	key []byte
	now func() time.Time
}

// NewSigner creates a Signer using key.
func NewSigner(key []byte) *Signer {
	copied := make([]byte, len(key))
	copy(copied, key)
	return &Signer{
		key: copied,
		now: time.Now,
	}
}

// Sign encodes msgID (and an optional expiration when ttl > 0) into a URL-safe token.
func (s *Signer) Sign(msgID int, ttl time.Duration) (string, error) {
	if msgID <= 0 {
		return "", fmt.Errorf("msgID must be positive: %d", msgID)
	}

	var payload [1 + binary.MaxVarintLen64 + 8 + macSize]byte
	n := 0
	if ttl > 0 {
		payload[0] = tokenVersionExpiring
		n = 1 + binary.PutUvarint(payload[1:], uint64(msgID))
		exp := uint64(s.now().Add(ttl).Unix())
		binary.BigEndian.PutUint64(payload[n:n+8], exp)
		n += 8
	} else {
		payload[0] = tokenVersionPermanent
		n = 1 + binary.PutUvarint(payload[1:], uint64(msgID))
	}

	mac := s.computeMAC(payload[:n])
	copy(payload[n:n+macSize], mac[:macSize])
	return base64.RawURLEncoding.EncodeToString(payload[:n+macSize]), nil
}

// SignForChannel encodes (channelID, msgID, optional ttl) into a compact HMAC-signed URL-safe token.
// When channelID <= 0, it falls back to Sign(msgID, ttl) for backwards-compatible LOG_CHANNEL tokens.
func (s *Signer) SignForChannel(channelID int64, msgID int, ttl time.Duration) (string, error) {
	if channelID <= 0 {
		return s.Sign(msgID, ttl)
	}
	if msgID <= 0 {
		return "", fmt.Errorf("msgID must be positive: %d", msgID)
	}

	var payload [1 + binary.MaxVarintLen64 + binary.MaxVarintLen64 + 8 + macSize]byte
	n := 1
	payload[0] = tokenVersionChannel
	n += binary.PutUvarint(payload[n:], uint64(channelID))
	n += binary.PutUvarint(payload[n:], uint64(msgID))
	var exp uint64
	if ttl > 0 {
		exp = uint64(s.now().Add(ttl).Unix())
	}
	binary.BigEndian.PutUint64(payload[n:n+8], exp)
	n += 8

	mac := s.computeMAC(payload[:n])
	copy(payload[n:n+macSize], mac[:macSize])
	return base64.RawURLEncoding.EncodeToString(payload[:n+macSize]), nil
}

// Verify validates token authenticity and optional expiry, returning the embedded msgID.
func (s *Signer) Verify(token string) (int, error) {
	_, id, err := s.VerifyWithChannel(token)
	return id, err
}

// VerifyWithChannel validates token authenticity and returns (channelID, msgID, err).
// Legacy LOG_CHANNEL tokens return channelID = 0.
func (s *Signer) VerifyWithChannel(token string) (int64, int, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < 1+1+macSize {
		return 0, 0, ErrInvalidToken
	}

	bodyLen := len(raw) - macSize
	body := raw[:bodyLen]
	tag := raw[bodyLen:]

	expected := s.computeMAC(body)
	if !hmac.Equal(tag, expected[:macSize]) {
		return 0, 0, ErrInvalidToken
	}

	ver := body[0]
	if ver == tokenVersionChannel {
		chVal, chBytes := binary.Uvarint(body[1:])
		if chBytes <= 0 || chVal == 0 || chVal > uint64(^uint64(0)>>1) {
			return 0, 0, ErrInvalidToken
		}
		off := 1 + chBytes
		idVal, idBytes := binary.Uvarint(body[off:])
		if idBytes <= 0 || idVal == 0 || idVal > uint64(^uint(0)>>1) {
			return 0, 0, ErrInvalidToken
		}
		rest := body[off+idBytes:]
		if len(rest) != 8 {
			return 0, 0, ErrInvalidToken
		}
		exp := int64(binary.BigEndian.Uint64(rest))
		if exp > 0 && s.now().Unix() > exp {
			return 0, 0, ErrExpiredToken
		}
		return int64(chVal), int(idVal), nil
	}

	idVal, idBytes := binary.Uvarint(body[1:])
	if idBytes <= 0 || idVal == 0 || idVal > uint64(^uint(0)>>1) {
		return 0, 0, ErrInvalidToken
	}
	rest := body[1+idBytes:]

	switch ver {
	case tokenVersionPermanent:
		if len(rest) != 0 {
			return 0, 0, ErrInvalidToken
		}
		return 0, int(idVal), nil
	case tokenVersionExpiring:
		if len(rest) != 8 {
			return 0, 0, ErrInvalidToken
		}
		exp := int64(binary.BigEndian.Uint64(rest))
		if s.now().Unix() > exp {
			return 0, 0, ErrExpiredToken
		}
		return 0, int(idVal), nil
	default:
		return 0, 0, ErrInvalidToken
	}
}

func (s *Signer) computeMAC(data []byte) []byte {
	h := hmac.New(sha256.New, s.key)
	_, _ = h.Write(data)
	return h.Sum(nil)
}

func (s *Signer) signSession(version byte, domainPrefix, subject string, ttl time.Duration, defaultTTL time.Duration) (string, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" || len(subject) > 128 {
		return "", fmt.Errorf("invalid session subject")
	}
	if ttl <= 0 {
		ttl = defaultTTL
	}

	exp := uint64(s.now().Add(ttl).Unix())
	body := make([]byte, 1+8+len(subject))
	body[0] = version
	binary.BigEndian.PutUint64(body[1:9], exp)
	copy(body[9:], subject)

	mac := s.computeMAC(append([]byte(domainPrefix), body...))
	full := append(body, mac[:macSize]...)
	return base64.RawURLEncoding.EncodeToString(full), nil
}

func (s *Signer) verifySession(token string, version byte, domainPrefix string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil || len(raw) < 1+8+1+macSize {
		return "", ErrInvalidToken
	}

	bodyLen := len(raw) - macSize
	body := raw[:bodyLen]
	tag := raw[bodyLen:]

	if body[0] != version {
		return "", ErrInvalidToken
	}

	expected := s.computeMAC(append([]byte(domainPrefix), body...))
	if !hmac.Equal(tag, expected[:macSize]) {
		return "", ErrInvalidToken
	}

	exp := int64(binary.BigEndian.Uint64(body[1:9]))
	if s.now().Unix() > exp {
		return "", ErrExpiredToken
	}
	return string(body[9:]), nil
}

// SignAdminSession creates a domain-separated, expiring HMAC-SHA256 session or SSO token for subject.
func (s *Signer) SignAdminSession(subject string, ttl time.Duration) (string, error) {
	return s.signSession(tokenVersionAdminSession, "tgdirl-admin:", subject, ttl, 24*time.Hour)
}

// VerifyAdminSession validates an admin session/SSO token created by SignAdminSession.
func (s *Signer) VerifyAdminSession(token string) (string, error) {
	return s.verifySession(token, tokenVersionAdminSession, "tgdirl-admin:")
}

// SignAppSession creates a domain-separated, long-lived HMAC-SHA256 Bearer token for the Android app.
func (s *Signer) SignAppSession(subject string, ttl time.Duration) (string, error) {
	return s.signSession(tokenVersionAppSession, "tgdirl-app:", subject, ttl, 30*24*time.Hour)
}

// VerifyAppSession validates a mobile app Bearer token created by SignAppSession.
func (s *Signer) VerifyAppSession(token string) (string, error) {
	return s.verifySession(token, tokenVersionAppSession, "tgdirl-app:")
}

// SignAdminSSO creates a dynamic, single-use HMAC-SHA256 admin SSO token with a random 128-bit nonce.
func (s *Signer) SignAdminSSO(subject string, ttl time.Duration) (string, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" || len(subject) > 128 {
		return "", fmt.Errorf("invalid session subject")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}

	var nonce [ssoNonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("generate sso nonce: %w", err)
	}

	exp := uint64(s.now().Add(ttl).Unix())
	body := make([]byte, 1+8+ssoNonceSize+len(subject))
	body[0] = tokenVersionAdminSSO
	binary.BigEndian.PutUint64(body[1:9], exp)
	copy(body[9:9+ssoNonceSize], nonce[:])
	copy(body[9+ssoNonceSize:], subject)

	mac := s.computeMAC(append([]byte("tgdirl-admin-sso:"), body...))
	full := append(body, mac[:macSize]...)
	return base64.RawURLEncoding.EncodeToString(full), nil
}

// VerifyAdminSSO validates a dynamic single-use admin SSO token created by SignAdminSSO,
// returning (subject, nonceHex, expiresAt, err).
func (s *Signer) VerifyAdminSSO(token string) (string, string, time.Time, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil || len(raw) < 1+8+ssoNonceSize+1+macSize {
		return "", "", time.Time{}, ErrInvalidToken
	}

	bodyLen := len(raw) - macSize
	body := raw[:bodyLen]
	tag := raw[bodyLen:]
	if body[0] != tokenVersionAdminSSO {
		return "", "", time.Time{}, ErrInvalidToken
	}

	expected := s.computeMAC(append([]byte("tgdirl-admin-sso:"), body...))
	if !hmac.Equal(tag, expected[:macSize]) {
		return "", "", time.Time{}, ErrInvalidToken
	}

	expUnix := int64(binary.BigEndian.Uint64(body[1:9]))
	exp := time.Unix(expUnix, 0).UTC()
	if s.now().Unix() > expUnix {
		return "", "", exp, ErrExpiredToken
	}

	nonceHex := hex.EncodeToString(body[9 : 9+ssoNonceSize])
	subject := string(body[9+ssoNonceSize:])
	return subject, nonceHex, exp, nil
}

// SanitizeFilename returns a safe single-segment filename suitable for HTTP paths
// and Content-Disposition headers.
func SanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || name == "/" {
		return "file.bin"
	}

	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}

	clean := strings.TrimSpace(b.String())
	if clean == "" || clean == "." || clean == ".." {
		return "file.bin"
	}

	// Keep UTF-8 intact while clamping byte length to avoid overly long URLs/headers.
	const maxBytes = 180
	if len(clean) > maxBytes {
		ext := path.Ext(clean)
		if len(ext) > 24 {
			ext = ""
		}
		limit := maxBytes - len(ext)
		cut := 0
		for i, r := range clean {
			rLen := utf8.RuneLen(r)
			if i+rLen > limit {
				break
			}
			cut = i + rLen
		}
		clean = clean[:cut] + ext
	}
	return clean
}

// ContentDisposition builds an RFC 6266 / RFC 5987 Content-Disposition header value
// with both an ASCII fallback filename and a UTF-8 filename* parameter.
func ContentDisposition(dispositionType, filename string) string {
	safe := SanitizeFilename(filename)

	var asciiFallback strings.Builder
	asciiFallback.Grow(len(safe))
	for _, r := range safe {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			asciiFallback.WriteRune(r)
		} else {
			asciiFallback.WriteByte('_')
		}
	}
	fb := asciiFallback.String()
	if fb == "" {
		fb = "file.bin"
	}

	encoded := strings.ReplaceAll(url.PathEscape(safe), "+", "%20")
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, dispositionType, fb, encoded)
}

func (s *Signer) clusterHMACKey() []byte {
	h := sha256.New()
	_, _ = h.Write([]byte("tg-dirl-cluster-hb-v1:"))
	_, _ = h.Write(s.key)
	return h.Sum(nil)
}

// SignClusterPayload computes a hex-encoded HMAC-SHA256 signature over timestamp ts and payload
// using a domain-separated subkey derived from SECRET_KEY.
func (s *Signer) SignClusterPayload(ts int64, payload []byte) string {
	if s == nil || len(s.key) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, s.clusterHMACKey())
	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], uint64(ts))
	_, _ = mac.Write(tsBuf[:])
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyClusterPayload validates ts freshness within maxSkew and checks sigHex in constant time.
func (s *Signer) VerifyClusterPayload(ts int64, payload []byte, sigHex string, maxSkew time.Duration) bool {
	if s == nil || len(s.key) == 0 || ts <= 0 {
		return false
	}
	if maxSkew <= 0 {
		maxSkew = 30 * time.Second
	}
	now := s.now()
	if s.now == nil {
		now = time.Now()
	}
	delta := now.Unix() - ts
	if delta < 0 {
		delta = -delta
	}
	if time.Duration(delta)*time.Second > maxSkew {
		return false
	}
	got, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil || len(got) != sha256.Size {
		return false
	}
	expectedHex := s.SignClusterPayload(ts, payload)
	expected, _ := hex.DecodeString(expectedHex)
	return hmac.Equal(got, expected)
}
