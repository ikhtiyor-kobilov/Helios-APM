package api_test

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/source"
)

// The telemetry stops at "a SET in POST /checkout"; with the failing line
// named and the code connected, the answer is the line that wrote the key.
func TestCacheWriters_NameTheLineInTheCodeThatWroteTheKey(t *testing.T) {
	dir := t.TempDir()
	code := "def product(pid):\n    return cache.hgetall(f\"product:{pid}\")\n\ndef checkout(it):\n    cache.hset(f\"product:{it}\", mapping={})\n    cache.set(f\"product:{it}\", \"dirty\")\n"
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := source.Parse(fmt.Sprintf(`{"orders":{"dir":%q}}`, dir), "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{cacheWriters: []model.CacheWriter{{Command: "SET", Operation: "POST /checkout", Type: "string", Calls: 3}}},
		Source:  reader,
		Logger:  slog.New(slog.DiscardHandler),
		Version: "test",
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	type answer struct {
		Code *source.KeyWrites `json:"code"`
	}
	rec := get(t, srv, "/api/v1/errors/cache-writers?range=1h&service=orders&read=HGETALL&file=/app/app.py&line=2")
	assertStatus(t, rec, http.StatusOK)
	got := decode[answer](t, rec)
	if got.Code == nil || got.Code.Key != "product:*" || len(got.Code.Writes) != 1 || got.Code.Writes[0].Line != 6 || got.Code.Writes[0].Command != "SET" {
		t.Fatalf("code = %+v, want app.py:6 SET (the HSET stores the hash the read needs)", got.Code)
	}

	// No code connected: the answer says so rather than leaving it out.
	rec = get(t, newServer(t, &fakeStore{}), "/api/v1/errors/cache-writers?range=1h&service=orders&read=HGETALL&file=app.py&line=2")
	if got := decode[answer](t, rec); got.Code == nil || got.Code.Reason != source.ReasonNotConfigured {
		t.Errorf("code = %+v, want not_configured", got.Code)
	}

	// A read whose type is unknown rules nothing out, so nothing is searched.
	rec = get(t, srv, "/api/v1/errors/cache-writers?range=1h&service=orders&read=EVAL&file=app.py&line=2")
	if got := decode[answer](t, rec); got.Code != nil {
		t.Errorf("code = %+v, want none for an untyped read", got.Code)
	}

	rec = get(t, srv, "/api/v1/errors/cache-writers?range=1h&service=orders&read=HGETALL&file=app.py&line=x")
	assertStatus(t, rec, http.StatusBadRequest)
}
