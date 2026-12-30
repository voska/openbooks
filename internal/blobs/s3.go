package blobs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// S3Config configures a zero-CGO, zero-dependency AWS SigV4 S3/RustFS/R2 blob backend.
type S3Config struct {
	Endpoint  string // e.g., "http://rustfs:9000" or "https://s3.us-east-1.amazonaws.com"
	Bucket    string
	Region    string // default "us-east-1"
	AccessKey string
	SecretKey string
	MaxBytes  int64
	Client    *http.Client
}

// S3Store implements Store against RustFS, AWS S3, Cloudflare R2, or Garage
// using standard path-style AWS Signature Version 4 requests.
type S3Store struct {
	endpoint  string
	bucket    string
	region    string
	accessKey string
	secretKey string
	maxBytes  int64
	client    *http.Client
	nowFn     func() time.Time
}

// NewS3Store constructs an S3/RustFS Store.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	ep := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if ep == "" || strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("s3 endpoint and bucket are required")
	}
	if _, err := url.ParseRequestURI(ep); err != nil {
		return nil, fmt.Errorf("invalid s3 endpoint %q: %w", ep, err)
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &S3Store{
		endpoint:  ep,
		bucket:    strings.Trim(cfg.Bucket, "/"),
		region:    region,
		accessKey: cfg.AccessKey,
		secretKey: cfg.SecretKey,
		maxBytes:  maxBytes,
		client:    client,
		nowFn:     func() time.Time { return time.Now().UTC() },
	}, nil
}

// Put uploads a content-addressed object to S3/RustFS.
func (s *S3Store) Put(ctx context.Context, r io.Reader, filename, mimeType string) (PutResult, error) {
	mt, err := ValidateAndNormalizeMIME(filename, mimeType)
	if err != nil {
		return PutResult{}, err
	}
	data, shaHex, err := ReadAndHash(r, s.maxBytes)
	if err != nil {
		return PutResult{}, err
	}
	key := StorageKeyForDigest(shaHex)

	req, err := s.signedRequest(ctx, http.MethodPut, key, data, shaHex, mt)
	if err != nil {
		return PutResult{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return PutResult{}, fmt.Errorf("s3 put %s: %w", key, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return PutResult{}, fmt.Errorf("s3 put %s failed (%d): %s", key, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	return PutResult{
		SHA256:     shaHex,
		StorageKey: key,
		ByteSize:   int64(len(data)),
		MIMEType:   mt,
	}, nil
}

// Get fetches a stored object stream from S3/RustFS.
func (s *S3Store) Get(ctx context.Context, storageKey string) (io.ReadCloser, error) {
	emptyHash := sha256Hex(nil)
	req, err := s.signedRequest(ctx, http.MethodGet, storageKey, nil, emptyHash, "")
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 get %s: %w", storageKey, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s", ErrNotFound, storageKey)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("s3 get %s failed (%d): %s", storageKey, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	return resp.Body, nil
}

// Has checks whether storageKey exists via HEAD.
func (s *S3Store) Has(ctx context.Context, storageKey string) (bool, error) {
	emptyHash := sha256Hex(nil)
	req, err := s.signedRequest(ctx, http.MethodHead, storageKey, nil, emptyHash, "")
	if err != nil {
		return false, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("s3 head %s: %w", storageKey, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	return false, fmt.Errorf("s3 head %s failed (%d)", storageKey, resp.StatusCode)
}

func (s *S3Store) signedRequest(ctx context.Context, method, key string, body []byte, payloadHash, contentType string) (*http.Request, error) {
	cleanKey := strings.TrimLeft(key, "/")
	fullURL := fmt.Sprintf("%s/%s/%s", s.endpoint, s.bucket, cleanKey)
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build s3 request: %w", err)
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	now := s.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	// Canonical headers (lowercase, sorted).
	hdrMap := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if contentType != "" {
		hdrMap["content-type"] = contentType
	}
	keys := make([]string, 0, len(hdrMap))
	for k := range hdrMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(strings.TrimSpace(hdrMap[k]))
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalURI := req.URL.EscapedPath()
	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		req.URL.RawQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	sigKey := deriveSigningKey(s.secretKey, dateStamp, s.region, "s3")
	signature := hex.EncodeToString(hmacSHA256(sigKey, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKey, scope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
	return req, nil
}

func deriveSigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
