package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/console"
)

// The console is embedded, so whether it is present depends on whether the
// frontend build ran before this one. Both outcomes are legitimate; what must
// hold either way is that the embed root resolves and the handler builds on it.

func TestConsoleAssets_RootResolves(t *testing.T) {
	assets, err := consoleAssets()
	if err != nil {
		t.Fatalf("consoleAssets: %v", err)
	}
	if _, err := fs.ReadDir(assets, "."); err != nil {
		t.Fatalf("embedded console root is not readable: %v", err)
	}
}

func TestConsoleAssets_ServeTheBuildWhenThereIsOne(t *testing.T) {
	assets, err := consoleAssets()
	if err != nil {
		t.Fatalf("consoleAssets: %v", err)
	}

	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Skip("console not built into this binary; run `make console` to cover this path")
	}

	// Vite names the entry bundle in the document. If the document is embedded
	// without the files it references, the console is broken in a way no Go
	// test upstream of this one would catch.
	for _, name := range referencedAssets(string(index)) {
		if _, err := fs.Stat(assets, name); err != nil {
			t.Errorf("index.html references %s, which is not embedded: %v", name, err)
		}
	}

	handler, err := console.Handler(console.Options{
		Assets: assets,
		API:    http.NotFoundHandler(),
	})
	if err != nil {
		t.Fatalf("console.Handler: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<div id=\"root\">") {
		t.Error("the served document is not the console shell")
	}
}

// referencedAssets pulls the /assets/... paths out of the built index.
func referencedAssets(document string) []string {
	var names []string
	for rest := document; ; {
		start := strings.Index(rest, "/assets/")
		if start < 0 {
			return names
		}
		rest = rest[start+1:]
		end := strings.IndexAny(rest, `"'`)
		if end < 0 {
			return names
		}
		names = append(names, rest[:end])
		rest = rest[end:]
	}
}
