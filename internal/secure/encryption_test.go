package secure

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEncryptor(t *testing.T, keyByte byte) *Encryptor {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = keyByte
	}
	enc, err := NewEncryptorFromConfig(base64.StdEncoding.EncodeToString(key), "")
	if err != nil {
		t.Fatalf("NewEncryptorFromConfig: %v", err)
	}
	return enc
}

func TestEncryptDecryptRoundtrip(t *testing.T) {
	enc := testEncryptor(t, 0x01)
	ciphertext, err := enc.Encrypt("secret value")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if ciphertext == "" || !strings.HasPrefix(ciphertext, "v1:") {
		t.Fatalf("Encrypt = %q, want v1-prefixed payload", ciphertext)
	}
	plain, err := enc.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if plain != "secret value" {
		t.Errorf("Decrypt = %q, want %q", plain, "secret value")
	}
	// Empty plaintext stays empty in both directions.
	if got, err := enc.Encrypt(""); err != nil || got != "" {
		t.Errorf("Encrypt(empty) = %q, %v; want empty, nil", got, err)
	}
	if got, err := enc.Decrypt(""); err != nil || got != "" {
		t.Errorf("Decrypt(empty) = %q, %v; want empty, nil", got, err)
	}
}

func TestDecryptRejectsTamperedAndWrongKey(t *testing.T) {
	enc := testEncryptor(t, 0x01)
	ciphertext, err := enc.Encrypt("secret value")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	// Flip the last payload character: GCM authentication must fail.
	tampered := ciphertext[:len(ciphertext)-1]
	if ciphertext[len(ciphertext)-1] == 'A' {
		tampered += "B"
	} else {
		tampered += "A"
	}
	if _, err := enc.Decrypt(tampered); err == nil {
		t.Errorf("Decrypt(tampered) succeeded, want error")
	}
	other := testEncryptor(t, 0x02)
	if _, err := other.Decrypt(ciphertext); err == nil {
		t.Errorf("Decrypt with wrong key succeeded, want error")
	}
	if _, err := enc.Decrypt("v9:AAAA"); err == nil {
		t.Errorf("Decrypt unsupported version succeeded, want error")
	}
}

func TestEncryptorKeyFilePersistence(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "app.key")
	first, err := NewEncryptorFromConfig("", keyPath)
	if err != nil {
		t.Fatalf("first NewEncryptorFromConfig: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("key file perm = %o, want 600", perm)
	}
	ciphertext, err := first.Encrypt("persisted secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	second, err := NewEncryptorFromConfig("", keyPath)
	if err != nil {
		t.Fatalf("second NewEncryptorFromConfig: %v", err)
	}
	plain, err := second.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("Decrypt with persisted key: %v", err)
	}
	if plain != "persisted secret" {
		t.Errorf("Decrypt = %q, want %q", plain, "persisted secret")
	}
}

func TestEncryptorKeyFileReadErrorDoesNotOverwrite(t *testing.T) {
	// A directory where the key file should be: ReadFile fails with a
	// non-NotExist error, which must surface instead of generating (and
	// persisting) a fresh key over whatever is there.
	keyPath := filepath.Join(t.TempDir(), "app.key")
	if err := os.Mkdir(keyPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := NewEncryptorFromConfig("", keyPath); err == nil {
		t.Fatalf("NewEncryptorFromConfig with unreadable key path succeeded, want error")
	}
}

func TestEncryptorRecoversEmptyKeyFile(t *testing.T) {
	// An empty file is the leftover of a crash between create and write;
	// it must be regenerated, not wedged forever.
	keyPath := filepath.Join(t.TempDir(), "app.key")
	if err := os.WriteFile(keyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncryptorFromConfig("", keyPath)
	if err != nil {
		t.Fatalf("empty key file not recovered: %v", err)
	}
	ct, err := enc.Encrypt("x")
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := NewEncryptorFromConfig("", keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := enc2.Decrypt(ct); err != nil || pt != "x" {
		t.Fatalf("roundtrip after recovery: %q %v", pt, err)
	}
}

func TestEncryptorRejectsShortEnvKey(t *testing.T) {
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))
	if _, err := NewEncryptorFromConfig(short, ""); err == nil {
		t.Fatalf("NewEncryptorFromConfig with 16-byte key succeeded, want error")
	}
}
