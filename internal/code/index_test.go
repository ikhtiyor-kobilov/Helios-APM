package code

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

// fakeGit serves a fixed tree, so the indexer can be exercised without a
// repository on disk.
type fakeGit struct {
	head    string
	files   map[string]string
	changed map[string][]FileChange

	// The indexer reads files from several goroutines, so the counter every
	// caching test asserts on is guarded.
	mu    sync.Mutex
	reads int
}

func (g *fakeGit) readCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reads
}

func (g *fakeGit) Resolve(context.Context, string) (string, error) { return g.head, nil }
func (g *fakeGit) Log(context.Context, LogOptions) ([]Commit, error) {
	return []Commit{{SHA: g.head, Short: g.head[:7], Author: "Ada", When: time.Now()}}, nil
}
func (g *fakeGit) Show(_ context.Context, sha string) (Commit, error) {
	return Commit{SHA: sha, Author: "Ada"}, nil
}
func (g *fakeGit) Diff(context.Context, string, string, ...string) ([]Hunk, error) { return nil, nil }
func (g *fakeGit) ChangedFiles(_ context.Context, from, to string) ([]FileChange, error) {
	return g.changed[from+".."+to], nil
}
func (g *fakeGit) Blame(context.Context, string, string, int, int) ([]BlameLine, error) {
	return nil, nil
}
func (g *fakeGit) ListFiles(context.Context, string) ([]string, error) {
	files := make([]string, 0, len(g.files))
	for name := range g.files {
		files = append(files, name)
	}
	// Sorted, because `git ls-tree` is: a fake that returned map order would
	// make every assertion about the order of an index a coin toss.
	sort.Strings(files)
	return files, nil
}
func (g *fakeGit) ReadFile(_ context.Context, _, file string) ([]byte, error) {
	g.mu.Lock()
	g.reads++
	g.mu.Unlock()
	body, ok := g.files[file]
	if !ok {
		return nil, context.Canceled
	}
	return []byte(body), nil
}

func testTree() *fakeGit {
	return &fakeGit{
		head: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		files: map[string]string{
			"internal/api/routes.go": `package api

func register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/orders/{id}", getOrder)
}

func getOrder(w http.ResponseWriter, r *http.Request) {
	service.Load(r.Context())
}
`,
			"internal/order/service.go": `package order

func Load(ctx context.Context) error {
	return client.Charge(ctx)
}
`,
			"internal/pay/client.go": `package pay

func Charge(ctx context.Context) error {
	_, err := http.Post("https://payments/charge", nil)
	return err
}
`,
			"node_modules/lodash/index.js": "module.exports = {};",
			"README.md":                    "# docs",
		},
	}
}

func TestIndexerFullRun(t *testing.T) {
	git := testTree()
	index, err := NewIndexer(git).Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if index.Mode != ModeFull || index.Commit != git.head {
		t.Fatalf("index = %s at %s", index.Mode, index.Commit)
	}
	if len(index.Files) != 3 {
		t.Fatalf("files indexed = %v", index.Files)
	}
	if index.FilesSkipped != 2 {
		t.Fatalf("skipped = %d, want the markdown and the vendored file", index.FilesSkipped)
	}
	if len(index.Languages) != 1 || index.Languages[0] != string(LangGo) {
		t.Fatalf("languages = %v", index.Languages)
	}
	if len(index.Routes) != 1 || index.Routes[0].Path != "/api/orders/{id}" {
		t.Fatalf("routes = %+v", index.Routes)
	}
	if len(index.Symbols) == 0 || len(index.Relations) == 0 {
		t.Fatal("no symbols or relations produced")
	}
	if !hasRule(index.Findings, "RULE-001") {
		t.Fatalf("static findings = %v", ruleIDs(index.Findings))
	}
}

// Incremental indexing is the difference between a feature that runs on every
// deploy and one that gets switched off.
func TestIndexerIncrementalRunTouchesOnlyChangedFiles(t *testing.T) {
	git := testTree()
	previous := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	git.changed = map[string][]FileChange{
		previous + ".." + git.head: {
			{Path: "internal/pay/client.go", Status: "M"},
			{Path: "internal/old/gone.go", Status: "D"},
			{Path: "internal/order/service.go", OldPath: "internal/order/svc.go", Status: "R"},
		},
	}

	index, err := NewIndexer(git).Index(context.Background(), validRepo(), previous)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if index.Mode != ModeIncremental || index.PreviousCommit != previous {
		t.Fatalf("mode = %s previous = %s", index.Mode, index.PreviousCommit)
	}
	if len(index.Files) != 2 {
		t.Fatalf("files = %v, want only the changed ones", index.Files)
	}
	if git.readCount() != 2 {
		t.Fatalf("read %d files, want 2", git.readCount())
	}
	// A deletion and a rename both have to remove the old path's facts, or the
	// call graph keeps edges into a file that no longer exists.
	if len(index.RemovedFiles) != 2 {
		t.Fatalf("removed = %v", index.RemovedFiles)
	}
}

func TestLookupResolvesRoutesSymbolsAndCallPaths(t *testing.T) {
	git := testTree()
	index, err := NewIndexer(git).Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	lookup := NewLookup(index)

	// Two frameworks write the same route differently, and the runtime
	// reports whichever the instrumentation produced; all of them must
	// resolve to the one registration.
	for _, path := range []string{"/api/orders/{id}", "/api/orders/:id", "/api/orders/<id>"} {
		if _, ok := lookup.Route("GET", path); !ok {
			t.Fatalf("route %q did not resolve", path)
		}
	}
	if _, ok := lookup.Route("GET", "/api/invoices/{id}"); ok {
		t.Fatal("an unrelated route resolved")
	}
	route, ok := lookup.Route("GET", "/api/orders/:id")
	if !ok || route.Handler != "getOrder" {
		t.Fatalf("route = %+v (%v)", route, ok)
	}

	symbol, ok := lookup.SymbolAt("internal/pay/client.go", 4)
	if !ok || symbol.Name != "Charge" {
		t.Fatalf("SymbolAt = %+v", symbol)
	}

	// endpoint → controller → service → client, from the call graph alone.
	path := lookup.CallPath("getOrder", 5)
	if len(path) < 2 {
		t.Fatalf("call path = %+v", path)
	}
	if path[0].Name != "Load" || path[1].Name != "Charge" {
		t.Fatalf("call path took the wrong route: %+v", path)
	}
	if len(lookup.Callers("Charge")) == 0 {
		t.Fatal("callers of Charge not indexed")
	}
}

// The parallel path must produce exactly the index the sequential one does.
// A run whose output depends on how many cores the box had is a run whose
// findings cannot be compared across two commits.
func TestIndexIsIdenticalWhateverTheWorkerCount(t *testing.T) {
	sequential := NewIndexer(testTree())
	sequential.Workers = 1
	first, err := sequential.Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("index: %v", err)
	}

	parallel := NewIndexer(testTree())
	parallel.Workers = 8
	second, err := parallel.Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("index: %v", err)
	}

	if !reflect.DeepEqual(first.Files, second.Files) {
		t.Fatalf("files differ:\n%v\n%v", first.Files, second.Files)
	}
	if !reflect.DeepEqual(first.Symbols, second.Symbols) {
		t.Fatalf("symbols differ: %d vs %d", len(first.Symbols), len(second.Symbols))
	}
	if !reflect.DeepEqual(first.Relations, second.Relations) {
		t.Fatalf("relations differ: %d vs %d", len(first.Relations), len(second.Relations))
	}
	if !reflect.DeepEqual(first.Findings, second.Findings) {
		t.Fatalf("findings differ: %d vs %d", len(first.Findings), len(second.Findings))
	}
	if !reflect.DeepEqual(first.Routes, second.Routes) || !reflect.DeepEqual(first.Languages, second.Languages) {
		t.Fatal("routes or languages differ")
	}
}
