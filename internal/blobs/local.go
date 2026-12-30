package blobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LocalStore stores content-addressed immutable blobs on the local filesystem
// inside `<root>/blobs/<sha[:2]>/<sha>` with atomic temp-write + rename.
type LocalStore struct {
	root     string
	maxBytes int64
}

// NewLocalStore creates a LocalStore rooted at dir.
func NewLocalStore(dir string, maxBytes int64) (*LocalStore, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve blob root %q: %w", dir, err)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	return &LocalStore{root: abs, maxBytes: maxBytes}, nil
}

// Put streams, hashes, validates, and atomically persists a blob (deduplicating by SHA-256).
func (s *LocalStore) Put(_ context.Context, r io.Reader, filename, mimeType string) (PutResult, error) {
	mt, err := ValidateAndNormalizeMIME(filename, mimeType)
	if err != nil {
		return PutResult{}, err
	}
	data, shaHex, err := ReadAndHash(r, s.maxBytes)
	if err != nil {
		return PutResult{}, err
	}
	key := StorageKeyForDigest(shaHex)
	dst, err := s.resolveSafePath(key)
	if err != nil {
		return PutResult{}, err
	}

	// Content-addressed dedupe: if identical digest already exists, skip rewriting.
	if _, statErr := os.Stat(dst); statErr == nil {
		return PutResult{
			SHA256:     shaHex,
			StorageKey: key,
			ByteSize:   int64(len(data)),
			MIMEType:   mt,
		}, nil
	}

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return PutResult{}, fmt.Errorf("mkdir blob shard: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return PutResult{}, fmt.Errorf("create temp blob: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return PutResult{}, fmt.Errorf("write temp blob: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return PutResult{}, fmt.Errorf("chmod temp blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return PutResult{}, fmt.Errorf("close temp blob: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return PutResult{}, fmt.Errorf("commit blob %s: %w", key, err)
	}

	return PutResult{
		SHA256:     shaHex,
		StorageKey: key,
		ByteSize:   int64(len(data)),
		MIMEType:   mt,
	}, nil
}

// Get opens a stored blob for streaming reads.
func (s *LocalStore) Get(_ context.Context, storageKey string) (io.ReadCloser, error) {
	dst, err := s.resolveSafePath(storageKey)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(dst) //nolint:gosec // path traversal blocked by resolveSafePath
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, storageKey)
	}
	if err != nil {
		return nil, fmt.Errorf("open blob %s: %w", storageKey, err)
	}
	return f, nil
}

// Has reports whether storageKey exists in the local blob store.
func (s *LocalStore) Has(_ context.Context, storageKey string) (bool, error) {
	dst, err := s.resolveSafePath(storageKey)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat blob %s: %w", storageKey, err)
	}
	return true, nil
}

func (s *LocalStore) resolveSafePath(storageKey string) (string, error) {
	clean := filepath.Clean(storageKey)
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("invalid storage key %q", storageKey)
	}
	full := filepath.Join(s.root, clean)
	rel, err := filepath.Rel(s.root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("storage key escapes root: %q", storageKey)
	}
	return full, nil
}
