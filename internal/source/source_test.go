package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func reader(t *testing.T) (*Reader, string) {
	t.Helper()
	dir := t.TempDir()
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	if err := os.MkdirAll(filepath.Join(dir, "orders"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orders", "app.py"), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Parse(fmt.Sprintf(`{"orders":{"dir":%q}}`, dir), "")
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func TestReadFindsTheFileUnderTheDeploymentPath(t *testing.T) {
	r, _ := reader(t)
	got := r.Read(context.Background(), "orders", "", "/app/src/orders/app.py", 100)
	if !got.Available || got.Path != "orders/app.py" {
		t.Fatalf("got %+v", got)
	}
	if got.Start != 50 || len(got.Lines) != 101 || got.Lines[got.Line-got.Start] != "line 100" {
		t.Errorf("window: start %d, %d lines, at line: %q", got.Start, len(got.Lines), got.Lines[got.Line-got.Start])
	}
}

func TestWindowStopsAtTheEndsOfTheFile(t *testing.T) {
	r, _ := reader(t)
	got := r.Read(context.Background(), "orders", "", "orders/app.py", 3)
	if got.Start != 1 || len(got.Lines) != 53 {
		t.Errorf("start %d, %d lines", got.Start, len(got.Lines))
	}
}

// The name is written by anyone with an ingest key.
func TestNameCannotLeaveTheRoot(t *testing.T) {
	r, dir := reader(t)
	secret := filepath.Join(filepath.Dir(dir), "outside.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(secret) })

	for _, name := range []string{"../outside.txt", "/x/../../outside.txt", `..\outside.txt`, ".git/config", "orders/.env", "prod.env", "server.pem", "id_rsa"} {
		got := r.Read(context.Background(), "orders", "", name, 1)
		if got.Available {
			t.Errorf("%q was served: %+v", name, got)
		}
		if got.Reason != ReasonRefused {
			t.Errorf("%q: reason %q", name, got.Reason)
		}
	}
}

// A link inside the root that points out of it is not followed.
func TestSymlinkOutOfTheRootIsNotFollowed(t *testing.T) {
	r, dir := reader(t)
	outside := filepath.Join(t.TempDir(), "secret.py")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "orders", "link.py")); err != nil {
		t.Skip("cannot create a symlink here:", err)
	}
	if got := r.Read(context.Background(), "orders", "", "orders/link.py", 1); got.Available {
		t.Fatalf("followed a link out of the root: %+v", got)
	}
}

func TestUnconnectedServiceSaysSo(t *testing.T) {
	r, _ := reader(t)
	if got := r.Read(context.Background(), "payments", "", "main.go", 1); got.Reason != ReasonNotConfigured {
		t.Errorf("reason %q", got.Reason)
	}
}

func TestLineBeyondTheFileIsNotHighlighted(t *testing.T) {
	r, _ := reader(t)
	if got := r.Read(context.Background(), "orders", "", "orders/app.py", 9999); got.Available {
		t.Errorf("highlighted a line the file does not have: %+v", got)
	}
}

func TestSecretsInCodeAreRedacted(t *testing.T) {
	got := excerptOf("a.py", []byte(`DB = "postgresql://shop:hunter2@db:5432/shop"`), 1)
	if strings.Contains(strings.Join(got.Lines, ""), "hunter2") {
		t.Errorf("a password reached the screen: %+v", got.Lines)
	}
}

func TestGitLabReadsThroughTheAPI(t *testing.T) {
	var asked, token string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, token = r.URL.EscapedPath()+"?"+r.URL.RawQuery, r.Header.Get("PRIVATE-TOKEN")
		if !strings.Contains(r.URL.EscapedPath(), "svc%2Forders%2Fapp.py") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "first\nsecond\n")
	}))
	defer server.Close()

	r, err := Parse(fmt.Sprintf(`{"orders":{"gitlab":%q,"project":"team/shop","ref":"v2","path":"svc"}}`, server.URL), "tok")
	if err != nil {
		t.Fatal(err)
	}
	got := r.Read(context.Background(), "orders", "", "/app/orders/app.py", 2)
	if !got.Available || got.Lines[1] != "second" {
		t.Fatalf("got %+v (asked %s)", got, asked)
	}
	if token != "tok" || !strings.Contains(asked, "team%2Fshop") || !strings.Contains(asked, "ref=v2") {
		t.Errorf("asked %s with token %q", asked, token)
	}
}

func TestParseRefusesAnEntryThatSaysNothing(t *testing.T) {
	if _, err := Parse(`{"orders":{}}`, ""); err == nil {
		t.Error("an empty entry was accepted")
	}
	if _, err := Parse(`not json`, ""); err == nil {
		t.Error("bad JSON was accepted")
	}
}

func TestGitLabRedirectDoesNotCarryTheToken(t *testing.T) {
	var leaked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "" {
			leaked.Store(true)
		}
	}))
	defer elsewhere.Close()
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/raw", http.StatusFound)
	}))
	defer gitlab.Close()

	reader, err := Parse(`{"orders":{"gitlab":"`+gitlab.URL+`","project":"1"}}`, "secret-token")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := reader.Read(context.Background(), "orders", "", "app.py", 1); got.Available || got.Reason != ReasonUnreadable {
		t.Errorf("a redirect answered %+v", got)
	}
	if leaked.Load() {
		t.Fatal("the token followed a redirect to another host")
	}
}

func TestSecretLookingNamesAreRefused(t *testing.T) {
	for _, name := range []string{"prod.env", "server.pem", "terraform.tfstate", "prod.tfvars", "id_ecdsa", "secrets.toml", "credentials.json", "deep/path/app.keystore"} {
		if _, ok := candidatesOf(name); ok {
			t.Errorf("%s was not refused", name)
		}
	}
	if _, ok := candidatesOf("src/app.py"); !ok {
		t.Error("ordinary code was refused")
	}
}

// The line in a stack trace is true of the release that threw it. A branch has
// usually moved on, so what is read is the release, or a reader is told it is
// not known to be.
func TestCodeIsReadAtTheReleaseThatFailed(t *testing.T) {
	var ref string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref = r.URL.Query().Get("ref")
		fmt.Fprint(w, "first\nsecond\n")
	}))
	defer server.Close()
	r, err := Parse(fmt.Sprintf(`{"tagged":{"gitlab":%[1]q,"project":"a/b","ref":"v{version}"},"branch":{"gitlab":%[1]q,"project":"a/b"}}`, server.URL), "")
	if err != nil {
		t.Fatal(err)
	}

	got := r.Read(context.Background(), "tagged", "1.4.2", "app.py", 1)
	if !got.Available || ref != "v1.4.2" || got.Ref != "v1.4.2" || !got.Release {
		t.Errorf("asked for ref %q, got %+v; want the failing release's tag", ref, got)
	}
	got = r.Read(context.Background(), "branch", "1.4.2", "app.py", 1)
	if !got.Available || ref != "main" || got.Ref != "main" || got.Release {
		t.Errorf("asked for ref %q, got %+v; want main, not claimed to be the release", ref, got)
	}
	// No version, or one that is no version, must not fall back to a branch
	// that would look just as right.
	for _, version := range []string{"", "1.0 beta", "../main", "a?b"} {
		ref = "not asked"
		if got := r.Read(context.Background(), "tagged", version, "app.py", 1); got.Reason != ReasonNoVersion || ref != "not asked" {
			t.Errorf("version %q: %+v, asked for %q", version, got, ref)
		}
	}
}
