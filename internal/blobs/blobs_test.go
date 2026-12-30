package blobs_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/voska/openbooks/internal/blobs"
)

func TestLocalStorePutGetDedupeAndSafety(t *testing.T) {
	ctx := context.Background()
	st, err := blobs.NewLocalStore(t.TempDir(), 1024)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	payload := []byte("%PDF-1.4 sample receipt bytes")
	res1, err := st.Put(ctx, bytes.NewReader(payload), "../../evil/receipt.pdf", "")
	if err != nil {
		t.Fatalf("Put 1: %v", err)
	}
	if res1.MIMEType != "application/pdf" || res1.ByteSize != int64(len(payload)) {
		t.Fatalf("unexpected put result: %+v", res1)
	}

	// Deduplicate identical upload.
	res2, err := st.Put(ctx, bytes.NewReader(payload), "receipt-copy.pdf", "application/pdf")
	if err != nil {
		t.Fatalf("Put 2: %v", err)
	}
	if res2.SHA256 != res1.SHA256 || res2.StorageKey != res1.StorageKey {
		t.Fatalf("expected identical content-addressed key, got %+v vs %+v", res2, res1)
	}

	// Stream back exact bytes.
	rc, err := st.Get(ctx, res1.StorageKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("blob bytes mismatch")
	}

	// Size cap enforcement.
	if _, err := st.Put(ctx, bytes.NewReader(make([]byte, 2048)), "huge.pdf", "application/pdf"); !errors.Is(err, blobs.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}

	// Disallowed MIME rejection.
	if _, err := st.Put(ctx, strings.NewReader("<script>alert(1)</script>"), "bad.html", "text/html"); !errors.Is(err, blobs.ErrUnsupportedMIME) {
		t.Fatalf("expected ErrUnsupportedMIME, got %v", err)
	}

	// Path traversal blocked on Get.
	if _, err := st.Get(ctx, "../../../etc/passwd"); err == nil {
		t.Fatal("expected path traversal rejection")
	}
}

func TestS3StoreRustFSCompatibleRoundTrip(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	objects := map[string][]byte{}

	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=rustfsadmin/") {
			http.Error(w, "missing sigv4", http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(b)
		case http.MethodHead:
			if _, ok := objects[r.URL.Path]; !ok {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	st, err := blobs.NewS3Store(blobs.S3Config{
		Endpoint:  mockS3.URL,
		Bucket:    "openbooks-blobs",
		Region:    "us-east-1",
		AccessKey: "rustfsadmin",
		SecretKey: "rustfssecret",
		Client:    mockS3.Client(),
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	payload := []byte("receipt-image-png-bytes")
	res, err := st.Put(ctx, bytes.NewReader(payload), "receipt.png", "image/png")
	if err != nil {
		t.Fatalf("S3 Put: %v", err)
	}
	has, err := st.Has(ctx, res.StorageKey)
	if err != nil || !has {
		t.Fatalf("S3 Has got %v err=%v", has, err)
	}
	rc, err := st.Get(ctx, res.StorageKey)
	if err != nil {
		t.Fatalf("S3 Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("S3 Get mismatch")
	}
}
