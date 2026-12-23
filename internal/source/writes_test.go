package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The bugshop's shape: GET /products/<id> reads a hash, checkout writes the
// same key as a string. Line numbers are the file's own.
const ordersApp = `cache = redis.Redis()

def products():
    cache.set("products", body, ex=30)

def product(pid):
    cached = cache.hgetall(f"product:{pid}")
    return cached

def warm(pid, row):
    cache.hset(f"product:{pid}", mapping=row)

def checkout(items):
    for it in items:
        cache.set(f"product:{it['product']}", "dirty")
        cache.set(f"product:{it['product']}:stock", 1)
`

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func dirReader(t *testing.T, dir string) *Reader {
	t.Helper()
	r, err := Parse(fmt.Sprintf(`{"orders":{"dir":%q}}`, dir), "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

var notHash = []string{"APPEND", "GETSET", "LPUSH", "MSET", "RPUSH", "SADD", "SET", "SETEX", "ZADD"}

func TestKeyWritesFindsTheLineThatWritesTheKeyAsAnotherType(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"orders/app.py":       ordersApp,
		"orders/jobs/warm.py": "def warm(r, pid):\n    r.setex(f\"product:{pid}\", 60, \"x\")\n",
		// Not code anybody deployed: skipped.
		"orders/venv/lib/redis.py": "cache.set(f\"product:{pid}\", 1)\n",
		"orders/.git/x.py":         "cache.set(f\"product:{pid}\", 1)\n",
		// Another language is not this service's.
		"orders/static/app.js": "redis.set(`product:${id}`, 1)\n",
	})
	got := dirReader(t, dir).KeyWrites(context.Background(), "orders", "", "/app/orders/app.py", 7, "HGETALL", notHash)

	if got.Reason != "" || got.Key != "product:*" {
		t.Fatalf("got %+v", got)
	}
	want := []CodeWrite{
		{Path: "orders/app.py", Line: 15, Command: "SET", Text: `cache.set(f"product:{it['product']}", "dirty")`},
		{Path: "orders/jobs/warm.py", Line: 2, Command: "SETEX", Text: `r.setex(f"product:{pid}", 60, "x")`},
	}
	if fmt.Sprint(got.Writes) != fmt.Sprint(want) {
		t.Errorf("writes = %+v\nwant     %+v", got.Writes, want)
	}
	if got.Files != 2 || got.Partial {
		t.Errorf("files %d partial %v, want 2 searched in full", got.Files, got.Partial)
	}
}

func TestKeyWritesSaysWhenTheReadPassesNoLiteralKey(t *testing.T) {
	dir := writeTree(t, map[string]string{"app.py": "key = make_key(pid)\ncache.hgetall(key)\n"})
	got := dirReader(t, dir).KeyWrites(context.Background(), "orders", "", "app.py", 2, "HGETALL", notHash)
	if got.Reason != ReasonNoKey {
		t.Errorf("got %+v, want no_key", got)
	}
}

func TestKeyWritesReportsWhyTheCodeCouldNotBeRead(t *testing.T) {
	dir := writeTree(t, map[string]string{"app.py": "x\n"})
	r := dirReader(t, dir)
	for _, tc := range []struct {
		service, file string
		line          int
		want          string
	}{
		{"payments", "app.py", 1, ReasonNotConfigured},
		{"orders", "../outside.py", 1, ReasonRefused},
		{"orders", "missing.py", 1, ReasonNotFound},
		{"orders", "app.py", 99, ReasonNotFound},
	} {
		if got := r.KeyWrites(context.Background(), tc.service, "", tc.file, tc.line, "HGETALL", notHash); got.Reason != tc.want {
			t.Errorf("%s %s:%d: reason %q, want %q", tc.service, tc.file, tc.line, got.Reason, tc.want)
		}
	}
}

// Each client writes its key its own way; the template is what is compared.
func TestKeyTemplates(t *testing.T) {
	for _, tc := range []struct{ line, read, want string }{
		{`cached = cache.hgetall(f"product:{pid}")`, "HGETALL", "product:*"},
		{"const v = await redis.hgetall(`product:${id}`)", "HGETALL", "product:*"},
		{`v, err := rdb.HGetAll(ctx, fmt.Sprintf("product:%d", id)).Result()`, "HGETALL", "product:*"},
		{`v, err := rdb.HGetAll(ctx, "product:"+id).Result()`, "HGETALL", "product:"},
		{`cache.hgetall("cart:%(user)s:items" % args)`, "HGETALL", "cart:*:items"},
		{`x = cache.hgetall(key) or {"a": "b"}`, "HGETALL", ""},
		{`cache.hgetall(f"{pid}")`, "HGETALL", ""},
	} {
		if got := keyOf(tc.line, callPattern([]string{tc.read})); got != tc.want {
			t.Errorf("keyOf(%s) = %q, want %q", tc.line, got, tc.want)
		}
	}
	pattern := callPattern(notHash)
	for _, tc := range []struct {
		line, key string
		want      bool
	}{
		{`rdb.Set(ctx, "product:"+id, v, 0)`, "product:*", true},
		{"await client.SET(`product:${id}`, v)", "product:*", true},
		{`cache.set("products", body)`, "product:*", false},
		{`cache.set(f"product:{pid}:stock", 1)`, "product:*", false},
		{`cache.hset(f"product:{pid}", mapping=row)`, "product:*", false},
		{`log("product:{pid}"); cache.set(other, 1)`, "product:*", false},
	} {
		if _, got := writeOf(tc.line, tc.key, pattern); got != tc.want {
			t.Errorf("writeOf(%s) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestKeyWritesAsksGitLabWhichFilesHoldTheKey(t *testing.T) {
	var searched string
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/search"):
			searched = r.URL.Query().Get("search")
			fmt.Fprint(w, `[{"path":"shop/orders/app.py"},{"path":"shop/orders/app.py"},{"path":"shop/payments/app.py"},{"path":"shop/orders/README.md"}]`)
		case strings.HasSuffix(r.URL.Path, "/raw"):
			if !strings.Contains(r.URL.Path, "shop%2Forders%2Fapp.py") && !strings.Contains(r.URL.RawPath, "shop%2Forders%2Fapp.py") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, ordersApp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gitlab.Close()

	r, err := Parse(fmt.Sprintf(`{"orders":{"gitlab":%q,"project":"7","path":"shop"}}`, gitlab.URL), "")
	if err != nil {
		t.Fatal(err)
	}
	got := r.KeyWrites(context.Background(), "orders", "", "/app/orders/app.py", 7, "HGETALL", notHash)
	if searched != "product:" {
		t.Errorf("searched for %q, want the key's fixed part", searched)
	}
	if got.Reason != "" || got.Files != 1 || len(got.Writes) != 1 || got.Writes[0].Line != 15 {
		t.Fatalf("got %+v, want orders/app.py:15 from one file", got)
	}
}
