package console

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// stubAPI answers with a marker so a test can tell which half of the handler
// served the request.
var stubAPI = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"served":"api","path":"` + r.URL.Path + `"}`))
})

func builtAssets() fs.FS {
	return fstest.MapFS{
		"index.html":              {Data: []byte("<!doctype html><div id=root></div>")},
		"assets/index-abc123.js":  {Data: []byte("console.log(1)")},
		"assets/index-abc123.css": {Data: []byte(":root{}")},
		"favicon.svg":             {Data: []byte("<svg/>")},
	}
}

func newHandler(t *testing.T, assets fs.FS) http.Handler {
	t.Helper()
	h, err := Handler(Options{Assets: assets, API: stubAPI})
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	return h
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestHandler_RequiresAnAPI(t *testing.T) {
	if _, err := Handler(Options{Assets: builtAssets()}); err == nil {
		t.Fatal("Handler accepted Options without an API handler")
	}
}

func TestHandler_RoutesAPIRequestsToTheAPI(t *testing.T) {
	h := newHandler(t, builtAssets())

	for _, target := range []string{"/api/v1/health", "/api/v1/traces?limit=1", "/api"} {
		rec := get(t, h, target)
		if !strings.Contains(rec.Body.String(), `"served":"api"`) {
			t.Errorf("%s was not routed to the API: %s", target, rec.Body)
		}
	}
}

func TestHandler_SendsAPIRequestsOfEveryMethod(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/silences", nil))

	// The method check belongs to the API, not to the static file server in
	// front of it; a POST must reach it rather than collect a 405 here.
	if !strings.Contains(rec.Body.String(), `"served":"api"`) {
		t.Errorf("POST to the API was answered by the console: %d %s", rec.Code, rec.Body)
	}
}

func TestHandler_ServesTheApp(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := get(t, h, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("index Cache-Control = %q, want no-cache", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"script-src 'self'", "frame-ancestors 'none'", "form-action 'self'", "object-src 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("Content-Security-Policy %q lacks %q", csp, directive)
		}
	}
	for header, want := range map[string]string{
		"X-Frame-Options":            "DENY",
		"Cross-Origin-Opener-Policy": "same-origin",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if !strings.Contains(rec.Header().Get("Permissions-Policy"), "camera=()") {
		t.Errorf("Permissions-Policy = %q, want the camera refused", rec.Header().Get("Permissions-Policy"))
	}
}

func TestHandler_ServesHashedBundlesAsImmutable(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := get(t, h, "/assets/index-abc123.js")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET bundle = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Errorf("Content-Type = %q, want text/javascript", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("hashed bundle Cache-Control = %q, want an immutable cache", got)
	}
}

func TestHandler_ServesUnhashedFilesWithoutACache(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := get(t, h, "/favicon.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /favicon.svg = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml" {
		t.Errorf("Content-Type = %q, want image/svg+xml", got)
	}
}

func TestHandler_FallsBackToTheAppForClientRoutes(t *testing.T) {
	h := newHandler(t, builtAssets())

	// Deep links are how anyone shares a view during an incident, so a reload
	// of one has to reach the app rather than a 404.
	for _, target := range []string{"/map", "/services/checkout", "/traces/abc/spans"} {
		rec := get(t, h, target)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "id=root") {
			t.Errorf("GET %s did not return the app document", target)
		}
	}
}

func TestHandler_MissingBundleIs404NotTheApp(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := get(t, h, "/assets/index-stale.js")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("stale bundle = %d, want 404 (returning the document would surface as a MIME error)", rec.Code)
	}
}

func TestHandler_RejectsPathsEscapingTheAssetRoot(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := get(t, h, "/assets/../../etc/passwd")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id=root") {
		t.Errorf("traversal attempt = %d %q, want the app document", rec.Code, rec.Body)
	}
}

func TestHandler_RejectsWriteMethodsOnTheApp(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q", got)
	}
}

func TestHandler_WithoutAssetsStillServesTheAPI(t *testing.T) {
	for name, assets := range map[string]fs.FS{
		"nil":   nil,
		"empty": fstest.MapFS{},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandler(t, assets)

			if body := get(t, h, "/api/v1/health").Body.String(); !strings.Contains(body, `"served":"api"`) {
				t.Errorf("API unreachable without a console build: %s", body)
			}

			rec := get(t, h, "/")
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("GET / = %d, want 503", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), "make console") {
				t.Error("the placeholder does not say how to build the console")
			}
		})
	}
}

func TestHandler_HeadRequestsCarryNoBody(t *testing.T) {
	h := newHandler(t, builtAssets())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD / = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD / returned %d bytes of body", rec.Body.Len())
	}
}
