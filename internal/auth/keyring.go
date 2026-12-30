package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"
)

const keyringService = "openbooks"

// ErrSecretNotFound indicates no secret is stored under the requested key.
var ErrSecretNotFound = errors.New("secret not found in keyring")

// KeyringBackend selects OS keychain (default) or local 0600 file fallback (headless servers).
func useFileKeyring() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("BOOKS_KEYRING_BACKEND")), "file")
}

// GenerateMasterKeyBase64 creates a fresh cryptographically random 32-byte AES-256-GCM key encoded as base64.
func GenerateMasterKeyBase64() (string, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("generate master key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

// EnsureMasterKey returns the existing keyring encryption key without overwriting it,
// or silently creates and persists a fresh 32-byte key on first use.
func EnsureMasterKey() (keyBase64, fingerprint, backend string, created bool, err error) {
	if existing, gErr := GetSecret("master_key"); gErr == nil && existing != "" {
		raw, pErr := ParseMasterKey(existing)
		if pErr == nil {
			backend = "os-keychain"
			if useFileKeyring() {
				backend = "file"
			}
			return base64.StdEncoding.EncodeToString(raw), KeyFingerprint(raw), backend, false, nil
		}
	}
	gen, err := GenerateMasterKeyBase64()
	if err != nil {
		return "", "", "", false, err
	}
	raw, err := ParseMasterKey(gen)
	if err != nil {
		return "", "", "", false, err
	}
	backend, err = SetSecret("master_key", gen)
	if err != nil {
		return "", "", "", false, err
	}
	return gen, KeyFingerprint(raw), backend, true, nil
}

// SetSecret persists a secret in the OS Keychain (macOS Keychain, Windows Credential Manager,
// Linux Secret Service), falling back to a 0600 local keyring file when headless.
func SetSecret(key, value string) (string, error) {
	if !useFileKeyring() {
		if err := keyring.Set(keyringService, key, value); err == nil {
			return "os-keychain", nil
		}
	}
	if err := setFileSecret(key, value); err != nil {
		return "", err
	}
	return "file", nil
}

// GetSecret retrieves a secret from OS Keychain (or file keyring fallback).
func GetSecret(key string) (string, error) {
	if !useFileKeyring() {
		if val, err := keyring.Get(keyringService, key); err == nil && val != "" {
			return val, nil
		}
	}
	return getFileSecret(key)
}

// DeleteSecret removes a secret from OS Keychain and file fallback.
func DeleteSecret(key string) error {
	_ = keyring.Delete(keyringService, key)
	_ = deleteFileSecret(key)
	return nil
}

func fileKeyringPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "books", "keyring.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "books", "keyring.json"), nil
}

func loadFileKeyring() (map[string]string, string, error) {
	p, err := fileKeyringPath()
	if err != nil {
		return nil, "", err
	}
	m := map[string]string{}
	raw, err := os.ReadFile(p) //nolint:gosec // user keyring path
	if errors.Is(err, os.ErrNotExist) {
		return m, p, nil
	}
	if err != nil {
		return nil, p, fmt.Errorf("read keyring file: %w", err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, p, fmt.Errorf("parse keyring file: %w", err)
		}
	}
	return m, p, nil
}

func setFileSecret(key, val string) error {
	m, p, err := loadFileKeyring()
	if err != nil {
		return err
	}
	m[key] = val
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("mkdir keyring dir: %w", err)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal keyring: %w", err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return fmt.Errorf("write keyring file: %w", err)
	}
	return nil
}

func getFileSecret(key string) (string, error) {
	m, _, err := loadFileKeyring()
	if err != nil {
		return "", err
	}
	val, ok := m[key]
	if !ok || val == "" {
		return "", ErrSecretNotFound
	}
	return val, nil
}

func deleteFileSecret(key string) error {
	m, p, err := loadFileKeyring()
	if err != nil {
		return err
	}
	if _, ok := m[key]; !ok {
		return nil
	}
	delete(m, key)
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal keyring: %w", err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return fmt.Errorf("write keyring file: %w", err)
	}
	return nil
}
