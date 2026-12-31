package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const wantCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self' data:; connect-src 'self'; frame-src blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func checkHeaders(t *testing.T, rec *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func TestEmbeddedShellHeaders(t *testing.T) {
	cssPath := filepath.Join(t.TempDir(), "skin.css")
	if err := os.WriteFile(cssPath, []byte(":root { --rail: #1a1b26; }\n"), 0o600); err != nil {
		t.Fatalf("write skin: %v", err)
	}
	handlers := map[string]http.Handler{
		"default": Handler(),
		"ui-css":  HandlerWithOptions(Options{CustomCSSPath: cssPath}),
	}
	for name, h := range handlers {
		for _, target := range []string{"/", "/index.html", "/e/northwind/receipts"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				t.Run(name+" "+method+" "+target, func(t *testing.T) {
					rec := serve(h, method, target)
					if rec.Code != http.StatusOK {
						t.Errorf("status = %d, want 200", rec.Code)
					}
					checkHeaders(t, rec, map[string]string{
						"Content-Security-Policy": wantCSP,
						"X-Content-Type-Options":  "nosniff",
						"Content-Type":            "text/html; charset=utf-8",
						"Cache-Control":           "no-cache",
					})
				})
			}
		}
	}

	checkHeaders(t, serve(handlers["ui-css"], http.MethodGet, "/custom.css"), map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Content-Type":           "text/css; charset=utf-8",
		"Cache-Control":          "no-cache",
	})
}

// The policy has no 'unsafe-inline', so an inline script in the shell would be blocked.
func TestCSPAllowsShellScripts(t *testing.T) {
	source, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	served := serve(Handler(), http.MethodGet, "/").Body.String()
	for name, html := range map[string]string{"web/index.html": string(source), "embedded shell": served} {
		for _, tag := range regexp.MustCompile(`(?i)<script[^>]*>`).FindAllString(html, -1) {
			if !strings.Contains(tag, ` src="/`) {
				t.Errorf("%s has a script the policy blocks: %s", name, tag)
			}
		}
	}
}

// Covers every built file, so it checks the real assets once `make build-web` has run.
func TestEmbeddedAssetHeaders(t *testing.T) {
	mimeTypes := map[string]string{
		".js":    "javascript",
		".css":   "text/css",
		".svg":   "image/svg+xml",
		".woff2": "font/woff2",
	}
	h := Handler()
	err := fs.WalkDir(embeddedFS, "dist", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "index.html" {
			return err
		}
		target := strings.TrimPrefix(name, "dist")
		want := map[string]string{"X-Content-Type-Options": "nosniff", "Cache-Control": "no-cache"}
		if strings.HasPrefix(target, "/assets/") {
			want["Cache-Control"] = "public, max-age=31536000, immutable"
		}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(method+" "+target, func(t *testing.T) {
				rec := serve(h, method, target)
				checkHeaders(t, rec, want)
				if got := rec.Header().Get("Content-Type"); !strings.Contains(got, mimeTypes[filepath.Ext(name)]) {
					t.Errorf("Content-Type = %q, want %q", got, mimeTypes[filepath.Ext(name)])
				}
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded UI: %v", err)
	}
}

func TestCustomDirAndDisabledHeaders(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html": "<!doctype html><script>document.title = 'custom'</script>",
		"app.js":     "document.title = 'custom'",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	custom := HandlerWithOptions(Options{Dir: dir})
	disabled := HandlerWithOptions(Options{Disabled: true})

	for _, tc := range []struct {
		name, target, nosniff string
		handler               http.Handler
	}{
		{"custom shell", "/", "nosniff", custom},
		{"custom deep link", "/e/northwind/receipts", "nosniff", custom},
		{"custom asset", "/app.js", "nosniff", custom},
		{"custom unknown API path", "/v1/missing", "", custom},
		{"no UI", "/", "", disabled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(tc.handler, http.MethodGet, tc.target)
			checkHeaders(t, rec, map[string]string{
				"Content-Security-Policy": "",
				"X-Content-Type-Options":  tc.nosniff,
			})
		})
	}
}
