// Package console serves the HELIOS console: the built single-page app and,
// on the same origin, the read API it talks to.
//
// Same origin is the whole point of this package. The console is reached at
// whatever address the operator publishes — a bare IP more often than a name —
// and an app that called the API on a second origin would need either an API
// base URL baked into the bundle at build time or a CORS allow-list edited one
// address at a time. Mounting the API under /api/ here lets the app fetch
// relative paths and be right wherever it is served from.
package console

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// Options configures Handler.
type Options struct {
	// Assets is the built single-page app, rooted at its index.html. It may be
	// absent: a checkout that has never run the frontend build still has to
	// compile, and the API half of this handler still has to work.
	Assets fs.FS

	// API handles every request under /api/. Required.
	API http.Handler

	Logger *slog.Logger
}

// Handler routes API requests to the API and everything else to the app.
func Handler(opts Options) (http.Handler, error) {
	if opts.API == nil {
		return nil, errors.New("console: Handler requires an API handler")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}

	h := &handler{assets: opts.Assets, api: opts.API, logger: opts.Logger}

	if opts.Assets != nil {
		index, err := fs.ReadFile(opts.Assets, indexFile)
		switch {
		case err == nil:
			h.index = index
		case errors.Is(err, fs.ErrNotExist):
			// Not an error. The binary is expected to be built without the
			// console during Go-only work; saying so once at boot beats
			// failing to start.
			opts.Logger.Warn("console assets are not built; serving build instructions instead")
		default:
			return nil, fmt.Errorf("console: reading %s: %w", indexFile, err)
		}
	}
	return h, nil
}

const (
	apiPrefix = "/api/"
	// hashedPrefix is where Vite writes content-hashed bundles. A new build
	// changes the name, so those are the only files safe to cache forever.
	hashedPrefix = "assets/"
	indexFile    = "index.html"
)

type handler struct {
	assets fs.FS
	api    http.Handler
	index  []byte
	logger *slog.Logger
}

// Built reports whether a console bundle was compiled into this binary.
func (h *handler) Built() bool { return h.index != nil }

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, apiPrefix) {
		h.api.ServeHTTP(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "the console serves GET and HEAD only", http.StatusMethodNotAllowed)
		return
	}

	if !h.Built() {
		h.serveNotBuilt(w, r)
		return
	}

	name, ok := assetName(r.URL.Path)
	if ok && h.serveAsset(w, r, name) {
		return
	}

	// A missing hashed bundle means a stale index is asking for a file this
	// build no longer has. Answering with the index would hand JavaScript to
	// something expecting JavaScript's URL and produce a MIME error instead of
	// a 404 anyone can read.
	if strings.HasPrefix(name, hashedPrefix) {
		http.NotFound(w, r)
		return
	}

	h.serveIndex(w, r)
}

// assetName turns a request path into a path within the asset FS. It reports
// false for anything that is not a plain file reference.
func assetName(urlPath string) (string, bool) {
	clean := path.Clean("/" + urlPath)
	if clean == "/" {
		return "", false
	}
	name := strings.TrimPrefix(clean, "/")
	if name == "" || !fs.ValidPath(name) {
		return "", false
	}
	return name, true
}

// serveAsset writes the named file and reports whether it existed.
func (h *handler) serveAsset(w http.ResponseWriter, r *http.Request, name string) bool {
	if name == indexFile {
		// The app owns "/" as its address; serving the same bytes at a second
		// URL only splits the browser cache.
		return false
	}

	body, err := fs.ReadFile(h.assets, name)
	if err != nil {
		return false
	}

	if strings.HasPrefix(name, hashedPrefix) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	h.write(w, r, name, body)
	return true
}

func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	// Every route of the app returns this document, so it must never be held
	// past a deploy: it is what names the hashed bundles.
	w.Header().Set("Cache-Control", "no-cache")
	h.write(w, r, indexFile, h.index)
}

func (h *handler) serveNotBuilt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	securityHeaders(w)
	w.WriteHeader(http.StatusServiceUnavailable)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(notBuiltPage)
}

// write sends a file body with the headers a browser needs to trust it.
func (h *handler) write(w http.ResponseWriter, r *http.Request, name string, body []byte) {
	if ct := contentType(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	securityHeaders(w)
	// A zero modification time keeps Last-Modified off the response: every
	// file in an embedded FS reports the same instant, which would make it a
	// lie rather than a cache key. The hashed names do that job.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}

// contentType resolves a type from the extension.
//
// The Go standard table is built from the host's mime.types, which on a
// minimal container image is missing or wrong for exactly the extensions a
// bundle is made of, so those are pinned here.
func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".ico":
		return "image/x-icon"
	default:
		return mime.TypeByExtension(path.Ext(name))
	}
}

// securityHeaders locks the document down to what the console actually needs.
//
// The policy allows inline styles because React writes style attributes, but
// not inline script: the bundle is a file, and anything injecting a <script>
// into this document did not come from the build.
func securityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	// The console needs no camera, microphone, location or payment, and a
	// policy that says so means a script that got in cannot ask for them.
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	// Another origin that opens the console in a window gets no handle on it.
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"worker-src 'self'",
		"base-uri 'none'",
		"form-action 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
	}, "; "))
}

var notBuiltPage = []byte(`<!doctype html>
<html lang="en">
<meta charset="utf-8">
<title>HELIOS console — not built</title>
<style>
  body { background:#0b0d12; color:#e6e9ef; font:15px/1.6 ui-sans-serif,system-ui,sans-serif;
         margin:0; display:grid; place-items:center; min-height:100vh; }
  main { max-width:34rem; padding:2rem; }
  h1 { font-size:1.25rem; margin:0 0 .75rem; color:#f5a524; }
  code { background:#171b24; border:1px solid #222835; border-radius:4px; padding:.15rem .4rem; }
  p { color:#8b93a7; }
</style>
<main>
  <h1>The console has not been built</h1>
  <p>This binary was compiled without the front-end bundle. Build it and start
     the stack again:</p>
  <p><code>make console</code> then <code>make up</code>, or <code>make up</code>
     alone, which builds it inside the image.</p>
  <p>The read API on this port is unaffected: <code>/api/v1/health</code>.</p>
</main>
`)
