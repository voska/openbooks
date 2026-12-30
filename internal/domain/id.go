package domain

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// IDLength is the fixed length of a Crockford Base32 ULID string.
	IDLength = 26
	// ulidAlphabet is Crockford's Base32 alphabet (excludes I, L, O, U).
	ulidAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

var (
	// ErrInvalidID indicates a malformed or unsafe resource identifier.
	ErrInvalidID = errors.New("invalid identifier")
	// ErrInvalidDate indicates a malformed YYYY-MM-DD accounting date.
	ErrInvalidDate = errors.New("invalid accounting date")
	// ErrInvalidSlug indicates a malformed entity/dimension slug.
	ErrInvalidSlug = errors.New("invalid slug")
)

var (
	ulidMu      sync.Mutex
	ulidLastMs  uint64
	ulidEntropy [10]byte
)

// ID is a monotonic, lexicographically sortable 26-character ULID.
type ID string

// NewID generates a cryptographically random monotonic ULID at the current UTC time.
func NewID() ID {
	return NewIDAt(time.Now().UTC())
}

// NewIDAt generates a monotonic ULID for the given timestamp.
func NewIDAt(t time.Time) ID {
	ms := uint64(max(t.UnixMilli(), 0))

	ulidMu.Lock()
	defer ulidMu.Unlock()

	if ms == ulidLastMs {
		// Increment 80-bit entropy monotonically within the same millisecond.
		for i := len(ulidEntropy) - 1; i >= 0; i-- {
			ulidEntropy[i]++
			if ulidEntropy[i] != 0 {
				break
			}
		}
	} else {
		ulidLastMs = ms
		if _, err := rand.Read(ulidEntropy[:]); err != nil {
			panic(fmt.Sprintf("crypto/rand failed: %v", err))
		}
	}

	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], ms)

	var raw [16]byte
	copy(raw[0:6], tsBuf[2:8])
	copy(raw[6:], ulidEntropy[:])

	return encodeULID(raw)
}

func encodeULID(raw [16]byte) ID {
	var out [IDLength]byte
	// Timestamp (first 48 bits -> 10 chars)
	out[0] = ulidAlphabet[(raw[0]&224)>>5]
	out[1] = ulidAlphabet[raw[0]&31]
	out[2] = ulidAlphabet[(raw[1]&248)>>3]
	out[3] = ulidAlphabet[((raw[1]&7)<<2)|((raw[2]&192)>>6)]
	out[4] = ulidAlphabet[(raw[2]&62)>>1]
	out[5] = ulidAlphabet[((raw[2]&1)<<4)|((raw[3]&240)>>4)]
	out[6] = ulidAlphabet[((raw[3]&15)<<1)|((raw[4]&128)>>7)]
	out[7] = ulidAlphabet[(raw[4]&124)>>2]
	out[8] = ulidAlphabet[((raw[4]&3)<<3)|((raw[5]&224)>>5)]
	out[9] = ulidAlphabet[raw[5]&31]
	// Entropy (remaining 80 bits -> 16 chars)
	out[10] = ulidAlphabet[(raw[6]&248)>>3]
	out[11] = ulidAlphabet[((raw[6]&7)<<2)|((raw[7]&192)>>6)]
	out[12] = ulidAlphabet[(raw[7]&62)>>1]
	out[13] = ulidAlphabet[((raw[7]&1)<<4)|((raw[8]&240)>>4)]
	out[14] = ulidAlphabet[((raw[8]&15)<<1)|((raw[9]&128)>>7)]
	out[15] = ulidAlphabet[(raw[9]&124)>>2]
	out[16] = ulidAlphabet[((raw[9]&3)<<3)|((raw[10]&224)>>5)]
	out[17] = ulidAlphabet[raw[10]&31]
	out[18] = ulidAlphabet[(raw[11]&248)>>3]
	out[19] = ulidAlphabet[((raw[11]&7)<<2)|((raw[12]&192)>>6)]
	out[20] = ulidAlphabet[(raw[12]&62)>>1]
	out[21] = ulidAlphabet[((raw[12]&1)<<4)|((raw[13]&240)>>4)]
	out[22] = ulidAlphabet[((raw[13]&15)<<1)|((raw[14]&128)>>7)]
	out[23] = ulidAlphabet[(raw[14]&124)>>2]
	out[24] = ulidAlphabet[((raw[14]&3)<<3)|((raw[15]&224)>>5)]
	out[25] = ulidAlphabet[raw[15]&31]
	return ID(out[:])
}

// ParseID validates a ULID string and rejects control characters or URL/path metacharacters.
func ParseID(raw string) (ID, error) {
	if len(raw) != IDLength {
		return "", fmt.Errorf("%w: must be %d characters", ErrInvalidID, IDLength)
	}
	if raw[0] > '7' {
		return "", fmt.Errorf("%w: timestamp overflow", ErrInvalidID)
	}
	for i := range IDLength {
		if !strings.ContainsRune(ulidAlphabet, rune(raw[i])) {
			return "", fmt.Errorf("%w: illegal character at position %d", ErrInvalidID, i)
		}
	}
	return ID(raw), nil
}

// String returns the ULID string.
func (id ID) String() string { return string(id) }

// Date represents a calendar accounting date in strict YYYY-MM-DD format
// (never a UTC timestamp, preventing timezone midnight shifts on year boundaries).
type Date string

// ParseDate validates a strict ISO-8601 YYYY-MM-DD calendar date.
func ParseDate(raw string) (Date, error) {
	s := strings.TrimSpace(raw)
	if len(s) != 10 {
		return "", fmt.Errorf("%w: %q (expected YYYY-MM-DD)", ErrInvalidDate, raw)
	}
	parsed, err := time.Parse("2006-01-02", s)
	if err != nil || parsed.Format("2006-01-02") != s {
		return "", fmt.Errorf("%w: %q", ErrInvalidDate, raw)
	}
	return Date(s), nil
}

// TodayUTC returns the current UTC calendar date.
func TodayUTC() Date {
	return Date(time.Now().UTC().Format("2006-01-02"))
}

// String returns the YYYY-MM-DD string.
func (d Date) String() string { return string(d) }

// AddDays returns a new calendar Date shifted by days (positive or negative).
func (d Date) AddDays(days int) Date {
	t, err := time.Parse("2006-01-02", string(d))
	if err != nil {
		return d
	}
	return Date(t.AddDate(0, 0, days).Format("2006-01-02"))
}

// ValidateSlug checks a URL-safe, traversal-safe lowercase slug (e.g., "example-studio").
func ValidateSlug(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) < 1 || len(s) > 64 {
		return "", fmt.Errorf("%w: length must be 1..64", ErrInvalidSlug)
	}
	for i := range len(s) {
		ch := s[i]
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		isSep := ch == '-' || ch == '_'
		if !isLower && !isDigit && !isSep {
			return "", fmt.Errorf("%w: %q may contain only a-z, 0-9, '-', '_'", ErrInvalidSlug, raw)
		}
		if i == 0 && !isLower && !isDigit {
			return "", fmt.Errorf("%w: %q must start with a letter or digit", ErrInvalidSlug, raw)
		}
	}
	return s, nil
}
