// Package webui embeds the compiled OpenBooks single-page web application
// into the single static Go binary via //go:embed, while supporting
// PocketBase-style static directory overrides (--ui-dir), headless mode
// (--no-ui), and lightweight CSS skin injection (--ui-css).
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// embeddedCSP covers only the bundled app. A --ui-dir frontend may rely on inline
// scripts or other origins, so it gets no policy. blob: serves receipt previews, and
// data: lets a --ui-css skin carry its own images and fonts.
const embeddedCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self' data:; connect-src 'self'; frame-src blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

//go:embed all:dist
var embeddedFS embed.FS

// Options configures how the OpenBooks Web UI is served.
type Options struct {
	// Dir serves a custom static SPA folder instead of the embedded UI.
	Dir string
	// Disabled turns off the Web UI completely (headless API + MCP mode).
	Disabled bool
	// CustomCSSPath serves an operator-configured CSS skin at /custom.css
	// and injects a <link> tag into index.html.
	CustomCSSPath string
}

// Handler returns an http.Handler serving the embedded SPA with client-side
// routing fallback, while returning RFC 9457 JSON 404 responses for unknown
// /v1/* API paths rather than index.html.
func Handler() http.Handler {
	return HandlerWithOptions(Options{})
}

// HandlerWithOptions returns an http.Handler configured according to opts.
func HandlerWithOptions(opts Options) http.Handler {
	var rootFS fs.FS
	var initErr error
	if !opts.Disabled {
		if opts.Dir != "" {
			rootFS = os.DirFS(opts.Dir)
		} else {
			rootFS, initErr = fs.Sub(embeddedFS, "dist")
		}
	}

	var fileServer http.Handler
	if rootFS != nil {
		fileServer = http.FileServer(http.FS(rootFS))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path

		// Unknown /v1/* or /scim/* paths must return JSON 404, never the SPA shell.
		if p == "/v1" || strings.HasPrefix(p, "/v1/") || p == "/scim" || strings.HasPrefix(p, "/scim/") {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"urn:openbooks:error:not_found","title":"Not Found","status":404,"detail":"API endpoint not found"}`))
			return
		}

		// Never leak one-time invite URL tokens via Referer headers.
		if strings.HasPrefix(p, "/invite/") {
			w.Header().Set("Referrer-Policy", "no-referrer")
		}

		if opts.Disabled {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"urn:openbooks:error:ui_disabled","title":"Not Found","status":404,"detail":"Web UI is disabled (--no-ui)"}`))
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")

		if initErr != nil || rootFS == nil {
			http.Error(w, "web ui assets unavailable", http.StatusInternalServerError)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Serve live-read operator CSS skin when --ui-css is configured.
		if opts.CustomCSSPath != "" && p == "/custom.css" {
			cssBytes, readErr := os.ReadFile(opts.CustomCSSPath) //nolint:gosec // operator-configured --ui-css path
			if readErr != nil {
				http.Error(w, "custom css unavailable", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(cssBytes)
			}
			return
		}

		cleaned := strings.TrimPrefix(path.Clean("/"+p), "/")
		if cleaned != "" && cleaned != "." && cleaned != "index.html" {
			if info, statErr := fs.Stat(rootFS, cleaned); statErr == nil && !info.IsDir() {
				if strings.HasPrefix(cleaned, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		indexBytes, readErr := fs.ReadFile(rootFS, "index.html")
		if readErr != nil {
			indexBytes = []byte("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>OpenBooks</title></head><body><p>OpenBooks Web UI assets not built. Run <code>make build-web</code>.</p></body></html>\n")
		} else if opts.CustomCSSPath != "" {
			indexBytes = injectCustomCSSLink(indexBytes)
		}

		if opts.Dir == "" {
			w.Header().Set("Content-Security-Policy", embeddedCSP)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(indexBytes)
		}
	})
}

const customCSSLinkTag = `<link rel="stylesheet" href="/custom.css" />`

func injectCustomCSSLink(html []byte) []byte {
	if bytes.Contains(html, []byte(`href="/custom.css"`)) {
		return html
	}
	lower := bytes.ToLower(html)
	idx := bytes.Index(lower, []byte("</head>"))
	if idx < 0 {
		return append(html, []byte("\n"+customCSSLinkTag+"\n")...)
	}
	out := make([]byte, 0, len(html)+len(customCSSLinkTag)+2)
	out = append(out, html[:idx]...)
	out = append(out, []byte("  "+customCSSLinkTag+"\n  ")...)
	out = append(out, html[idx:]...)
	return out
}
