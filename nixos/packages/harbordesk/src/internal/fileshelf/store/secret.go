package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"sync"
)

var (
	// ErrConfigKeyMissing is returned when credential encryption or decryption
	// is attempted without a configured encryption key.
	ErrConfigKeyMissing = errors.New("config encryption key not configured")

	configKey struct {
		sync.RWMutex
		key []byte
	}
)

func deriveConfigKey(secret []byte) []byte {
	if len(secret) == 0 {
		return nil
	}
	sum := sha256.Sum256(secret)
	return append([]byte(nil), sum[:]...)
}

// SetConfigKey configures the default authenticated encryption key for mount credentials.
// Prefer db.SetConfigKey on *DB instances to avoid sharing mutable global state.
func SetConfigKey(secret []byte) {
	derived := deriveConfigKey(secret)
	configKey.Lock()
	configKey.key = derived
	configKey.Unlock()
}

func defaultConfigKey() []byte {
	configKey.RLock()
	defer configKey.RUnlock()
	return append([]byte(nil), configKey.key...)
}

// SetConfigKey configures authenticated encryption for mount credentials on this DB instance.
func (db *DB) SetConfigKey(secret []byte) {
	derived := deriveConfigKey(secret)
	db.keyMu.Lock()
	db.configKey = derived
	db.keyMu.Unlock()
}

func (db *DB) effectiveConfigKey() []byte {
	db.keyMu.RLock()
	key := append([]byte(nil), db.configKey...)
	db.keyMu.RUnlock()
	if len(key) > 0 {
		return key
	}
	return defaultConfigKey()
}

func protectWithKey(raw string, key []byte) (string, error) {
	if raw == "" || raw == "{}" || strings.HasPrefix(raw, "v1:") {
		return raw, nil
	}
	if len(key) == 0 {
		return "", ErrConfigKeyMissing
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(raw), nil)
	return "v1:" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func unprotectWithKey(raw string, key []byte) (string, error) {
	if !strings.HasPrefix(raw, "v1:") {
		return raw, nil
	}
	if len(key) == 0 {
		return "", ErrConfigKeyMissing
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "v1:"))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("corrupted encrypted config")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func ProtectConfigJSON(raw string) (string, error) {
	return protectWithKey(raw, defaultConfigKey())
}

func UnprotectConfigJSON(raw string) (string, error) {
	return unprotectWithKey(raw, defaultConfigKey())
}

// DeriveSubkey derives a domain-separated 32-byte key from a master key using HMAC-SHA256.
func DeriveSubkey(master []byte, purpose string) []byte {
	if len(master) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("harbordesk-subkey:" + purpose))
	return mac.Sum(nil)
}

func (db *DB) purposeKey(purpose string) []byte {
	return DeriveSubkey(db.effectiveConfigKey(), purpose)
}

// ProtectPurposeJSON encrypts sensitive payloads under a domain-separated subkey ("v2:" prefix).
func (db *DB) ProtectPurposeJSON(purpose, raw string) (string, error) {
	if raw == "" || raw == "{}" {
		return raw, nil
	}
	if strings.HasPrefix(raw, "v2:") {
		return raw, nil
	}
	sealed, err := protectWithKey(raw, db.purposeKey(purpose))
	if err != nil {
		return "", err
	}
	return "v2:" + strings.TrimPrefix(sealed, "v1:"), nil
}

// UnprotectPurposeJSON decrypts "v2:" domain-separated payloads, falling back to legacy "v1:".
func (db *DB) UnprotectPurposeJSON(purpose, raw string) (string, error) {
	if strings.HasPrefix(raw, "v2:") {
		return unprotectWithKey("v1:"+strings.TrimPrefix(raw, "v2:"), db.purposeKey(purpose))
	}
	return unprotectWithKey(raw, db.effectiveConfigKey())
}
