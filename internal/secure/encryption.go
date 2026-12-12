// Package secure provides AES-256-GCM encryption for secrets
// persisted in the store (provider API keys, MCP OAuth state).
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const cipherVersion = "v1"

// Encryptor encrypts and decrypts secrets with AES-256-GCM.
type Encryptor struct {
	key []byte
}

// NewEncryptorFromConfig creates an Encryptor from an env-provided key or an
// auto-generated key persisted at keyPath (matching Yara's app.key pattern).
//
//   - If envValue is non-empty, it is decoded (base64 or hex) and used directly.
//   - Otherwise the file at keyPath is read.  If missing, a new 32-byte key is
//     generated, written to keyPath with 0600 permissions, and used.
func NewEncryptorFromConfig(envValue, keyPath string) (*Encryptor, error) {
	key, err := resolveKey(envValue, keyPath)
	if err != nil {
		return nil, err
	}
	return &Encryptor{key: key}, nil
}

// Encrypt encrypts plain text with AES-256-GCM.
// Returns a version-prefixed, base64-encoded string.
func (e *Encryptor) Encrypt(plain string) (string, error) {
	if strings.TrimSpace(plain) == "" {
		return "", nil
	}
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plain), nil)
	payload := append(nonce, ciphertext...)
	return cipherVersion + ":" + base64.StdEncoding.EncodeToString(payload), nil
}

// Decrypt reverses Encrypt.
func (e *Encryptor) Decrypt(encoded string) (string, error) {
	if strings.TrimSpace(encoded) == "" {
		return "", nil
	}
	parts := strings.SplitN(encoded, ":", 2)
	if len(parts) != 2 || parts[0] != cipherVersion {
		return "", fmt.Errorf("unsupported cipher version")
	}
	payload, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(payload) < nonceSize {
		return "", fmt.Errorf("invalid encrypted payload")
	}
	nonce := payload[:nonceSize]
	ciphertext := payload[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// resolveKey returns a 32-byte key from either envValue or a file at keyPath.
// If neither exists, it generates a new key and writes it to keyPath.
func resolveKey(envValue, keyPath string) ([]byte, error) {
	if envValue != "" {
		key, err := decodeKey(envValue)
		if err != nil {
			return nil, fmt.Errorf("decode APP_ENCRYPTION_KEY: %w", err)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("APP_ENCRYPTION_KEY must resolve to 32 bytes")
		}
		return key, nil
	}
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o755); err != nil {
		return nil, fmt.Errorf("create key dir: %w", err)
	}
	// Open (creating if needed) and hold an exclusive flock for the whole
	// read-or-generate sequence: concurrent first boots serialize here, so
	// nobody reads the file half-written and nobody generates a competing
	// key. This replaces the create-then-write O_EXCL pattern, whose crash
	// window left a permanently empty key file.
	f, err := os.OpenFile(keyPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open app key: %w", err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, fmt.Errorf("lock app key: %w", err)
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	content, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read app key: %w", err)
	}
	if trimmed := strings.TrimSpace(string(content)); trimmed != "" {
		key, err := decodeKey(trimmed)
		if err != nil {
			return nil, fmt.Errorf("decode local app key: %w", err)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("local app key must resolve to 32 bytes")
		}
		return key, nil
	}
	// Empty (fresh file, or one left by a crash before any write): generate.
	// Nothing can have been encrypted with a key that was never persisted,
	// so generating now cannot orphan existing data.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate app key: %w", err)
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(key)); err != nil {
		return nil, fmt.Errorf("write app key: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, fmt.Errorf("sync app key: %w", err)
	}
	return key, nil
}

// decodeKey tries to interpret value as base64, then hex.
func decodeKey(value string) ([]byte, error) {
	if value == "" {
		return nil, fmt.Errorf("empty key")
	}
	if raw, err := base64.StdEncoding.DecodeString(value); err == nil {
		return raw, nil
	}
	if raw, err := hex.DecodeString(value); err == nil {
		return raw, nil
	}
	return nil, fmt.Errorf("expected base64 or hex encoded key")
}
