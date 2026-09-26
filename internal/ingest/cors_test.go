package ingest_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/helios-io/helios/internal/ingest"
)

func corsRequest(h http.Handler, method, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/v1/traces", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if method == http.MethodOptions {
		req.Header.Set("Access-Control-Request-Method", "POST")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBrowserCORS(t *testing.T) {
	reached := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached++ })

	off := ingest.BrowserCORS(next, nil)
	if rec := corsRequest(off, http.MethodPost, "https://shop.example.com"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS answered with no origins configured")
	}

	listed := ingest.BrowserCORS(next, []string{"https://shop.example.com/"})
	rec := corsRequest(listed, http.MethodOptions, "https://shop.example.com")
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://shop.example.com" {
		t.Fatalf("preflight = %d %v", rec.Code, rec.Header())
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("the collector allowed credentials from a browser")
	}
	if rec := corsRequest(listed, http.MethodOptions, "https://evil.example.net"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("an unlisted origin was allowed")
	}

	before := reached
	if rec := corsRequest(listed, http.MethodPost, "https://shop.example.com"); rec.Header().Get("Access-Control-Allow-Origin") == "" || reached != before+1 {
		t.Fatal("an allowed POST was not passed on with its CORS header")
	}

	anyOrigin := ingest.BrowserCORS(next, []string{"*"})
	if rec := corsRequest(anyOrigin, http.MethodPost, "https://anything.example.org"); rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("wildcard = %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
}
