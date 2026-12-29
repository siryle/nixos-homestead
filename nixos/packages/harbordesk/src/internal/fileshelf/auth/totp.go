package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriod = 30
	totpDigits = 6
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a 160-bit random RFC 6238 secret encoded in unpadded base32.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return totpBase32.EncodeToString(buf), nil
}

// BuildOTPAuthURI formats a standard otpauth://totp/... URI for authenticator apps.
func BuildOTPAuthURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the 6-digit RFC 6238 TOTP code for secret at timestamp t.
func GenerateTOTPCode(secret string, t time.Time) (string, error) {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := totpBase32.DecodeString(norm)
	if err != nil || len(key) < 10 {
		return "", fmt.Errorf("invalid TOTP secret")
	}
	return generateTOTPCodeAtStep(key, t.Unix()/totpPeriod), nil
}

func generateTOTPCodeAtStep(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	code %= 1000000
	return fmt.Sprintf("%06d", code)
}

// IsStrongTOTPSecret checks that secret decodes to at least 160 bits (20 bytes).
func IsStrongTOTPSecret(secret string) bool {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := totpBase32.DecodeString(norm)
	return err == nil && len(key) >= 20
}

// VerifyTOTPStep validates a 6-digit TOTP code allowing ±1 time step and returns the matched step.
func VerifyTOTPStep(secret, code string, now time.Time) (int64, bool) {
	c := strings.TrimSpace(code)
	c = strings.ReplaceAll(c, " ", "")
	if len(c) != totpDigits {
		return 0, false
	}
	for _, r := range c {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := totpBase32.DecodeString(norm)
	if err != nil || len(key) < 10 {
		return 0, false
	}
	baseStep := now.Unix() / totpPeriod
	for skew := int64(-1); skew <= 1; skew++ {
		step := baseStep + skew
		expect := generateTOTPCodeAtStep(key, step)
		if subtle.ConstantTimeCompare([]byte(expect), []byte(c)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// VerifyTOTP validates a 6-digit TOTP code allowing ±1 time step (30s skew).
func VerifyTOTP(secret, code string, now time.Time) bool {
	_, ok := VerifyTOTPStep(secret, code, now)
	return ok
}

// GenerateWebDAVAppPassword generates a random revocable app password and its SHA-256 hash.
func GenerateWebDAVAppPassword() (plain string, hash string, err error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	var b strings.Builder
	b.WriteString("hd_")
	for i, v := range raw {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	plain = b.String()
	return plain, HashWebDAVAppPassword(plain), nil
}

// HashWebDAVAppPassword hashes a WebDAV app password with domain-separated SHA-256.
func HashWebDAVAppPassword(plain string) string {
	sum := sha256.Sum256([]byte("harbordesk-webdav-app:" + strings.TrimSpace(plain)))
	return hex.EncodeToString(sum[:])
}

// HashRecoveryCode hashes a normalized recovery code with SHA-256.
func HashRecoveryCode(code string) string {
	norm := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), "-", ""), " ", ""))
	sum := sha256.Sum256([]byte("harbordesk-totp-recovery:" + norm))
	return hex.EncodeToString(sum[:])
}

// GenerateRecoveryCodes creates n single-use recovery codes (format XXXX-XXXX) and their SHA-256 hashes.
func GenerateRecoveryCodes(n int) (plain []string, hashes []string, err error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	plain = make([]string, 0, n)
	hashes = make([]string, 0, n)
	raw := make([]byte, 8)
	for i := 0; i < n; i++ {
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		var b strings.Builder
		for j, v := range raw {
			if j == 4 {
				b.WriteByte('-')
			}
			b.WriteByte(alphabet[int(v)%len(alphabet)])
		}
		code := b.String()
		plain = append(plain, code)
		hashes = append(hashes, HashRecoveryCode(code))
	}
	return plain, hashes, nil
}
