package code

import (
	"strings"
	"testing"
)

func validRepo() Repository {
	return Repository{
		Name:              "orders",
		Provider:          ProviderGitHub,
		URL:               "https://github.com/acme/orders",
		ProjectIdentifier: "acme/orders",
		DefaultBranch:     "main",
		LocalPath:         "/srv/repos/orders",
		Services:          []string{"orders-api"},
	}.Normalize()
}

func TestRepositoryValidate(t *testing.T) {
	if err := validRepo().Validate(); err != nil {
		t.Fatalf("valid repository rejected: %v", err)
	}

	cases := map[string]func(*Repository){
		"missing name":      func(r *Repository) { r.Name = "" },
		"bad provider":      func(r *Repository) { r.Provider = "bitbucket" },
		"relative path":     func(r *Repository) { r.LocalPath = "repos/orders" },
		"local, no path":    func(r *Repository) { r.Provider, r.LocalPath = ProviderLocal, "" },
		"missing url":       func(r *Repository) { r.URL = "" },
		"missing project":   func(r *Repository) { r.ProjectIdentifier = "" },
		"missing branch":    func(r *Repository) { r.DefaultBranch = "" },
		"token in ref":      func(r *Repository) { r.AuthSecretRef = "glpat-abc123" },
		"credential in url": func(r *Repository) { r.URL = "https://user:pass@github.com/acme/orders" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			repo := validRepo()
			mutate(&repo)
			if err := repo.Validate(); err == nil {
				t.Fatalf("expected %s to be rejected", name)
			}
		})
	}
}

// A local repository has no web UI and no project identifier, and must still
// be indexable: it is how the platform is used before anybody wires a token.
func TestLocalRepositoryNeedsOnlyAPath(t *testing.T) {
	repo := Repository{
		Name:      "helios",
		Provider:  ProviderLocal,
		LocalPath: "/opt/SRE/helios",
	}.Normalize()
	if err := repo.Validate(); err != nil {
		t.Fatalf("local repository rejected: %v", err)
	}
	if repo.DefaultBranch != "main" {
		t.Fatalf("default branch not defaulted: %q", repo.DefaultBranch)
	}
	if links := repo.LinksFor("main", "internal/code/repo.go", 12, "abc"); links.File != "" {
		t.Fatalf("local repository produced a web link: %+v", links)
	}
}

func TestTokenComesFromTheEnvironmentOnly(t *testing.T) {
	repo := validRepo()
	repo.AuthSecretRef = "HELIOS_TEST_REPO_TOKEN"

	if _, ok := repo.Token(); ok {
		t.Fatal("token resolved with no environment variable set")
	}
	t.Setenv("HELIOS_TEST_REPO_TOKEN", "s3cret")
	token, ok := repo.Token()
	if !ok || token != "s3cret" {
		t.Fatalf("token = %q, %v", token, ok)
	}
	// The secret must not be reachable from the stored struct itself.
	if strings.Contains(repo.AuthSecretRef, "s3cret") {
		t.Fatal("secret leaked into the stored reference")
	}
}

func TestLinksFor(t *testing.T) {
	github := validRepo().LinksFor("abc123", "internal/pay/client.go", 184, "deadbeef")
	if github.File != "https://github.com/acme/orders/blob/abc123/internal/pay/client.go#L184" {
		t.Fatalf("github file link: %s", github.File)
	}
	if github.Blame != "https://github.com/acme/orders/blame/abc123/internal/pay/client.go#L184" {
		t.Fatalf("github blame link: %s", github.Blame)
	}
	if github.Commit != "https://github.com/acme/orders/commit/deadbeef" {
		t.Fatalf("github commit link: %s", github.Commit)
	}

	gitlab := validRepo()
	gitlab.Provider = ProviderGitLabSelf
	gitlab.URL = "https://git.acme.internal/platform/orders"
	links := gitlab.LinksFor("", "src/Pay.java", 0, "")
	if links.File != "https://git.acme.internal/platform/orders/-/blob/main/src/Pay.java" {
		t.Fatalf("gitlab file link: %s", links.File)
	}
	if links.Commit != "" {
		t.Fatalf("commit link built without a sha: %s", links.Commit)
	}
}

func TestNormalizeDeduplicatesServices(t *testing.T) {
	repo := Repository{
		Name:      " orders ",
		Provider:  ProviderLocal,
		LocalPath: "/srv/orders/",
		Services:  []string{"orders-api", "", "orders-api", "orders-worker"},
	}.Normalize()
	if repo.Name != "orders" || repo.LocalPath != "/srv/orders" {
		t.Fatalf("not trimmed: %+v", repo)
	}
	if len(repo.Services) != 2 {
		t.Fatalf("services = %v", repo.Services)
	}
	if !repo.Serves("Orders-API") || repo.Serves("payments") {
		t.Fatalf("Serves is wrong for %v", repo.Services)
	}
}

// A hosted repository is linked by its URL alone: the change timeline reads
// its commits from the provider, and only indexing needs a clone.
func TestHostedRepositoryNeedsNoPath(t *testing.T) {
	repo := Repository{Provider: ProviderGitHub, URL: "https://github.com/acme/orders.git"}.Normalize()
	if err := repo.Validate(); err != nil {
		t.Fatalf("hosted repository without a path rejected: %v", err)
	}
	if repo.ProjectIdentifier != "acme/orders" || repo.Name != "acme/orders" || repo.URL != "https://github.com/acme/orders" {
		t.Fatalf("defaults not derived from the URL: %+v", repo)
	}
}
