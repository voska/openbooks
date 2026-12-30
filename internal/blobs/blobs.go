// Package blobs provides content-addressed immutable receipt and document storage
// across local directories (./blobs/) and S3-compatible object stores (RustFS, AWS S3, Cloudflare R2).
package blobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strings"
)

// DefaultMaxBytes caps uploaded attachments at 25 MiB unless overridden.
const DefaultMaxBytes int64 = 25 << 20

var (
	// ErrTooLarge indicates an attachment exceeded the configured byte cap.
	ErrTooLarge = errors.New("attachment exceeds maximum allowed size")
	// ErrUnsupportedMIME indicates a disallowed file type.
	ErrUnsupportedMIME = errors.New("unsupported attachment MIME type")
	// ErrNotFound indicates a requested blob key does not exist.
	ErrNotFound = errors.New("blob not found")
)

// AllowedMIMETypes restricts uploads to accounting evidence formats.
var AllowedMIMETypes = map[string]bool{
	"application/pdf":          true,
	"image/png":                true,
	"image/jpeg":               true,
	"image/webp":               true,
	"image/heic":               true,
	"image/tiff":               true,
	"text/csv":                 true,
	"text/plain":               true,
	"application/json":         true,
	"application/xml":          true,
	"text/xml":                 true,
	"application/octet-stream": true, // OFX/QFX/QBO statement files
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": true,
}

// PutResult describes a stored content-addressed blob.
type PutResult struct {
	SHA256     string `json:"sha256"`
	StorageKey string `json:"storage_key"`
	ByteSize   int64  `json:"byte_size"`
	MIMEType   string `json:"mime_type"`
}

// Store abstracts content-addressed immutable blob storage.
type Store interface {
	Put(ctx context.Context, r io.Reader, filename, mimeType string) (PutResult, error)
	Get(ctx context.Context, storageKey string) (io.ReadCloser, error)
	Has(ctx context.Context, storageKey string) (bool, error)
}

// StorageKeyForDigest returns the canonical sharded path `blobs/<aa>/<sha256>`.
func StorageKeyForDigest(shaHex string) string {
	return "blobs/" + shaHex[:2] + "/" + shaHex
}

// ValidateAndNormalizeMIME resolves MIME type from explicit hint or filename extension.
func ValidateAndNormalizeMIME(filename, rawMIME string) (string, error) {
	mt := strings.TrimSpace(rawMIME)
	if idx := strings.Index(mt, ";"); idx != -1 {
		mt = strings.TrimSpace(mt[:idx])
	}
	mt = strings.ToLower(mt)
	if mt == "" {
		ext := strings.ToLower(filepath.Ext(filename))
		switch ext {
		case ".ofx", ".qfx", ".qbo":
			mt = "application/octet-stream"
		case ".csv":
			mt = "text/csv"
		case ".pdf":
			mt = "application/pdf"
		case ".png":
			mt = "image/png"
		case ".jpg", ".jpeg":
			mt = "image/jpeg"
		case ".webp":
			mt = "image/webp"
		case ".json":
			mt = "application/json"
		case ".txt":
			mt = "text/plain"
		default:
			if guessed := mime.TypeByExtension(ext); guessed != "" {
				mt = strings.ToLower(strings.Split(guessed, ";")[0])
			} else {
				mt = "application/octet-stream"
			}
		}
	}
	if !AllowedMIMETypes[mt] {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedMIME, mt)
	}
	return mt, nil
}

// ReadAndHash reads up to maxBytes+1 from r, enforcing the size cap and returning bytes + SHA-256 hex.
func ReadAndHash(r io.Reader, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	limited := io.LimitReader(r, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", fmt.Errorf("read blob stream: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%w (%d bytes max)", ErrTooLarge, maxBytes)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

// SanitizeFilename strips directory components and control characters from an uploaded filename.
func SanitizeFilename(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f || r == '/' {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "attachment.bin"
	}
	return cleaned
}
