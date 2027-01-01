package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"

	"github.com/voska/openbooks/internal/errfmt"
)

const (
	// MinPasswordLength follows NIST SP 800-63B guidance without arbitrary composition rules.
	MinPasswordLength = 12
	// MaxPasswordLength prevents CPU DoS during password hashing.
	MaxPasswordLength = 256

	argonMemoryKiB = 64 * 1024 // 64 MiB
	argonTime      = 3
	argonThreads   = 4
	argonKeyLen    = 32
	argonSaltLen   = 16
)

var (
	dummyHashOnce sync.Once
	dummyHashVal  string
)

// HashPassword hashes a plaintext password using Argon2id and encodes it in standard PHC string format.
func HashPassword(password string) (string, error) {
	if len(password) < MinPasswordLength {
		return "", errfmt.New(
			errfmt.ExitUsage,
			"password_too_short",
			fmt.Sprintf("password must be at least %d characters", MinPasswordLength),
			"Choose a passphrase of at least 12 characters.",
			nil,
		)
	}
	if len(password) > MaxPasswordLength {
		return "", errfmt.New(
			errfmt.ExitUsage,
			"password_too_long",
			fmt.Sprintf("password must be at most %d characters", MaxPasswordLength),
			"",
			nil,
		)
	}

	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Key := base64.RawStdEncoding.EncodeToString(key)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKiB, argonTime, argonThreads, b64Salt, b64Key), nil
}

// VerifyPassword compares a plaintext password against a PHC-encoded Argon2id hash in constant time.
func VerifyPassword(password, encoded string) bool {
	if password == "" || encoded == "" || len(password) > MaxPasswordLength {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}

	var mem, iters uint32
	var threads uint8
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return false
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return false
		}
		switch k {
		case "m":
			mem = uint32(n)
		case "t":
			iters = uint32(n)
		case "p":
			if n == 0 || n > 255 {
				return false
			}
			threads = uint8(n)
		default:
			return false
		}
	}
	if mem == 0 || iters == 0 || threads == 0 {
		return false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false
	}
	wantKey, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(wantKey) == 0 {
		return false
	}
	// #nosec G115 -- wantKey length is bounded by PHC hash size (typically 32 bytes).
	gotKey := argon2.IDKey([]byte(password), salt, iters, mem, threads, uint32(len(wantKey)))
	return subtle.ConstantTimeCompare(wantKey, gotKey) == 1
}

// verifyDummyPassword equalizes timing when an unknown email is submitted at sign-in.
func verifyDummyPassword(password string) {
	dummyHashOnce.Do(func() {
		h, err := HashPassword("openbooks-dummy-timing-equalizer-passphrase")
		if err == nil {
			dummyHashVal = h
		}
	})
	if dummyHashVal != "" {
		_ = VerifyPassword(password, dummyHashVal)
	}
}
