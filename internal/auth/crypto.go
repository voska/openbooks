// Package auth implements field-level AES-256-GCM envelope encryption, RBAC
// roles, scoped API packs, and bearer token authentication.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	envelopePrefix     = "v1:"
	recoveryCodePrefix = "OBK1-"
)

var (
	// ErrInvalidMasterKey indicates a missing or improperly sized 32-byte key.
	ErrInvalidMasterKey = errors.New("invalid master key")
	// ErrDecryptFailed indicates ciphertext authentication or format failure.
	ErrDecryptFailed = errors.New("decrypt field failed")
)

// FieldCipher encrypts and decrypts sensitive database fields (bank tokens,
// OAuth refresh tokens, webhook secrets, vendor TINs) using AES-256-GCM.
type FieldCipher struct {
	aead        cipher.AEAD
	fingerprint string
}

// KeyFingerprint computes a deterministic, non-secret identifier (e.g. obk_fp_a1b2c3d4e5f6)
// for a 32-byte encryption key so OpenBooks can detect key mismatches cleanly without ever
// exposing secret material.
func KeyFingerprint(key []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte("openbooks.keyfp.v1:"))
	_, _ = h.Write(key)
	sum := h.Sum(nil)
	return "obk_fp_" + hex.EncodeToString(sum[:6])
}

// FormatRecoveryCode formats a 32-byte key as a human- and password-manager-friendly
// grouped recovery code (OBK1-XXXX-XXXX-...).
func FormatRecoveryCode(key []byte) string {
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key)
	var b strings.Builder
	b.WriteString(recoveryCodePrefix)
	for i := 0; i < len(encoded); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		end := i + 4
		if end > len(encoded) {
			end = len(encoded)
		}
		b.WriteString(encoded[i:end])
	}
	return b.String()
}

// ParseMasterKey parses a 32-byte AES-256 key encoded as an OBK1-... recovery code,
// 64 hex chars, or base64.
func ParseMasterKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("%w: empty key", ErrInvalidMasterKey)
	}
	upper := strings.ToUpper(s)
	if strings.HasPrefix(upper, recoveryCodePrefix) {
		cleaned := strings.ReplaceAll(strings.TrimPrefix(upper, recoveryCodePrefix), "-", "")
		cleaned = strings.ReplaceAll(cleaned, " ", "")
		b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
		if err == nil && len(b) == 32 {
			return b, nil
		}
		return nil, fmt.Errorf("%w: invalid OBK1 recovery code", ErrInvalidMasterKey)
	}
	if len(s) == 64 {
		b, err := hex.DecodeString(s)
		if err == nil && len(b) == 32 {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, fmt.Errorf("%w: must be an OBK1 recovery code, 64 hex chars, or 32-byte base64", ErrInvalidMasterKey)
}

// NewFieldCipher creates an AES-256-GCM FieldCipher from a 32-byte key.
func NewFieldCipher(key []byte) (*FieldCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("%w: expected 32 bytes, got %d", ErrInvalidMasterKey, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &FieldCipher{aead: aead, fingerprint: KeyFingerprint(key)}, nil
}

// Fingerprint returns the non-secret obk_fp_... identifier of this cipher's key.
func (c *FieldCipher) Fingerprint() string {
	if c == nil {
		return ""
	}
	return c.fingerprint
}

// Encrypt seals plaintext with a fresh random 96-bit nonce and optional
// associated data (e.g., entityID + ":" + fieldName) to bind ciphertext context.
func (c *FieldCipher) Encrypt(plaintext, aad string) (string, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return envelopePrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt authenticates and decrypts a versioned envelope produced by Encrypt.
func (c *FieldCipher) Decrypt(envelope, aad string) (string, error) {
	if !strings.HasPrefix(envelope, envelopePrefix) {
		return "", fmt.Errorf("%w: unsupported envelope version", ErrDecryptFailed)
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(envelope, envelopePrefix))
	if err != nil {
		return "", fmt.Errorf("%w: invalid base64: %w", ErrDecryptFailed, err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("%w: truncated ciphertext", ErrDecryptFailed)
	}
	nonce, ciphertext := raw[:ns], raw[ns:]
	plain, err := c.aead.Open(nil, nonce, ciphertext, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("%w: authentication tag mismatch", ErrDecryptFailed)
	}
	return string(plain), nil
}
