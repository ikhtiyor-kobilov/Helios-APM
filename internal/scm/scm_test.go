package scm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestGitLab_ListsAndDiffsCommits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/acme%2Forders/repository/commits":
			if r.URL.Query().Get("ref_name") != "main" {
				t.Errorf("ref_name = %q", r.URL.Query().Get("ref_name"))
			}
			_, _ = w.Write([]byte(`[{"id":"abcdef1234567","short_id":"abcdef12","title":"fix: retry","message":"fix: retry\n\nbody",
				"author_name":"Ann","authored_date":"2026-10-07T10:00:00Z","stats":{"additions":3,"deletions":1}}]`))
		case "/api/v4/projects/acme%2Forders/repository/commits/abcdef1234567":
			_, _ = w.Write([]byte(`{"id":"abcdef1234567","title":"fix: retry","author_name":"Ann","authored_date":"2026-10-07T10:00:00Z"}`))
		case "/api/v4/projects/acme%2Forders/repository/commits/abcdef1234567/diff":
			_, _ = w.Write([]byte(`[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1,2 @@\n-x\n+y\n+z\n"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, _ := For("gitlab_self_managed", server.Client())
	repo := Repo{URL: server.URL + "/acme/orders", Project: "acme/orders", Branch: "main", Token: "secret"}

	commits, err := client.Commits(context.Background(), repo, ListOptions{Since: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Title != "fix: retry" || commits[0].Message != "body" || commits[0].Additions != 3 {
		t.Fatalf("commits = %+v", commits)
	}

	detail, err := client.Commit(context.Background(), repo, "abcdef1234567")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.FileChanges) != 1 || detail.FileChanges[0].Additions != 2 || detail.FileChanges[0].Deletions != 1 {
		t.Fatalf("detail = %+v", detail)
	}

	repo.Token = "wrong"
	if _, err := client.Commits(context.Background(), repo, ListOptions{}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestGitHub_EnterpriseUsesAPIV3(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/acme/orders/commits" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[{"sha":"0123456789abcdef","html_url":"https://x","commit":{"message":"feat: a\n\nwhy",
			"author":{"name":"Bo","date":"2026-10-07T10:00:00Z"}},"parents":[{}]}]`))
	}))
	defer server.Close()

	client, _ := For("github", server.Client())
	commits, err := client.Commits(context.Background(), Repo{URL: server.URL + "/acme/orders", Project: "acme/orders"}, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Short != "01234567" || commits[0].Title != "feat: a" || commits[0].Author != "Bo" {
		t.Fatalf("commits = %+v", commits)
	}
}

func TestValidateRepo_RefusesWhatARequestMustNotBeBuiltFrom(t *testing.T) {
	good := Repo{URL: "https://gitlab.example/acme/orders", Project: "acme/orders"}
	if err := ValidateRepo(good); err != nil {
		t.Fatalf("valid repository refused: %v", err)
	}
	for name, repo := range map[string]Repo{
		"file scheme":     {URL: "file:///etc/passwd", Project: "acme/orders"},
		"credentials":     {URL: "https://u:p@gitlab.example/acme/orders", Project: "acme/orders"},
		"path traversal":  {URL: "https://gitlab.example/x", Project: "acme/../../admin"},
		"query injection": {URL: "https://gitlab.example/x", Project: "acme/orders?x=1"},
	} {
		if err := ValidateRepo(repo); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestBlockedAddress(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "::1", "169.254.169.254", "0.0.0.0", "::ffff:127.0.0.1"} {
		if !blockedAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s allowed", raw)
		}
	}
	// A self-hosted GitLab on the office network is the main case.
	for _, raw := range []string{"192.0.2.112", "192.168.1.5", "140.82.112.3"} {
		if blockedAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s refused", raw)
		}
	}
}
