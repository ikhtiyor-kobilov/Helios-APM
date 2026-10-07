// Package code turns runtime evidence into source-code evidence.
//
// The layer above it — causal analysis and investigations — reasons in
// services, dependencies and fingerprints, and stops at the service boundary.
// This package continues the sentence: which file, which symbol, whose commit,
// what changed, and which of the deterministic code rules that location
// already broke.
//
// Everything here is derived from three inputs and nothing else: a working
// tree at a known commit, the Git history behind it, and runtime signals the
// collector already stored. There is no model, no embedding and no heuristic
// that cannot be printed as arithmetic beside its own result.
package code

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// Provider is where a repository lives.
//
// The distinction is not cosmetic: it decides how a permalink to a file, a
// line, a blame view and a commit is built, and those links are most of what a
// developer actually clicks during an incident.
type Provider string

const (
	ProviderGitHub     Provider = "github"
	ProviderGitLab     Provider = "gitlab"
	ProviderGitLabSelf Provider = "gitlab_self_managed"
	ProviderLocal      Provider = "local"
)

var providers = []Provider{ProviderGitHub, ProviderGitLab, ProviderGitLabSelf, ProviderLocal}

// Valid reports whether the provider is one this build knows.
func (p Provider) Valid() bool {
	for _, known := range providers {
		if known == p {
			return true
		}
	}
	return false
}

// Hosted reports whether the provider is reached over the network. A local
// repository has no web UI, so navigation links are suppressed rather than
// built from a guess.
func (p Provider) Hosted() bool { return p != ProviderLocal && p != "" }

// IndexStatus is where a repository is in its indexing lifecycle.
type IndexStatus string

const (
	StatusPending  IndexStatus = "pending"
	StatusIndexing IndexStatus = "indexing"
	StatusReady    IndexStatus = "ready"
	StatusFailed   IndexStatus = "failed"
)

// Repository is a connected source repository.
//
// It is the join between a service name, which is all runtime telemetry knows,
// and a working tree, which is where the answer lives.
type Repository struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`

	Provider Provider `json:"provider"`
	// URL is the browsable root — https://github.com/acme/orders. It is not
	// the clone URL: a clone URL can carry credentials in its userinfo, and
	// this field is rendered in the console.
	URL string `json:"url"`
	// ProjectIdentifier is what the provider's API calls the project:
	// "acme/orders" on GitHub, either that or a numeric id on GitLab.
	ProjectIdentifier string `json:"project_identifier"`
	DefaultBranch     string `json:"default_branch"`

	// LocalPath is the working tree the indexer parses. Every provider needs
	// one — the indexer reads files, not APIs — so a hosted repository is a
	// local clone plus the metadata needed to link back to its web UI.
	LocalPath string `json:"local_path"`

	// Services are the runtime service names this repository builds. A monorepo
	// maps to several; a service split across repositories maps from several.
	Services []string `json:"services"`
	// Languages is what the indexer found, not what anybody declared.
	Languages []string `json:"languages,omitempty"`

	// AuthSecretRef names an environment variable holding the token. The token
	// itself is never stored, never returned by the API and never logged: what
	// is stored is a name, which is useless on its own. Resolve() is the only
	// path from the name to the value.
	AuthSecretRef string `json:"auth_secret_ref,omitempty"`
	// AccessToken is a provider token stored with the repository, for a
	// private repository connected from the console. It is never serialised:
	// the API decodes it from its own request type and answers with HasToken.
	AccessToken string `json:"-"`
	HasToken    bool   `json:"has_token"`

	Status        IndexStatus `json:"indexing_status"`
	IndexedCommit string      `json:"indexed_commit,omitempty"`
	IndexedAt     time.Time   `json:"indexed_at,omitzero"`
	// LastError is the failure that stopped the last index run. Kept because a
	// repository stuck at "failed" with no reason is a support ticket.
	LastError string `json:"last_error,omitempty"`

	CreatedAt time.Time `json:"created_at,omitzero"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// Validate reports whether the repository can be indexed and linked.
func (r Repository) Validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("repository name is required")
	}
	if !r.Provider.Valid() {
		return fmt.Errorf("unknown provider %q", r.Provider)
	}
	// A hosted repository can be linked without a clone: its commits are read
	// from the provider's API. Only indexing needs a working tree, and a
	// local repository is nothing but one.
	if strings.TrimSpace(r.LocalPath) == "" && !r.Provider.Hosted() {
		return fmt.Errorf("local_path is required: the indexer parses a working tree")
	}
	if r.LocalPath != "" && !path.IsAbs(r.LocalPath) && !filepathIsAbs(r.LocalPath) {
		return fmt.Errorf("local_path %q must be absolute", r.LocalPath)
	}
	if r.Provider.Hosted() {
		if strings.TrimSpace(r.URL) == "" {
			return fmt.Errorf("url is required for provider %s", r.Provider)
		}
		parsed, err := url.Parse(r.URL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("url %q is not an absolute http(s) URL", r.URL)
		}
		if parsed.User != nil {
			// A URL with userinfo is a credential wearing a link's clothing,
			// and this field is rendered in the console and stored in plain
			// text. Refuse it rather than redact it silently.
			return fmt.Errorf("url must not contain credentials")
		}
		if strings.TrimSpace(r.ProjectIdentifier) == "" {
			return fmt.Errorf("project_identifier is required for provider %s", r.Provider)
		}
	}
	if strings.TrimSpace(r.DefaultBranch) == "" {
		return fmt.Errorf("default_branch is required")
	}
	if r.AuthSecretRef != "" && !validSecretRef(r.AuthSecretRef) {
		return fmt.Errorf("auth_secret_ref %q must be an environment variable name", r.AuthSecretRef)
	}
	return nil
}

// validSecretRef holds the reference to the shape of an environment variable
// name. Anything else is either a path or, far more likely, somebody pasting
// the token itself into the field.
func validSecretRef(ref string) bool {
	if len(ref) > 128 {
		return false
	}
	for i, ch := range ref {
		switch {
		case ch >= 'A' && ch <= 'Z', ch == '_':
		case ch >= '0' && ch <= '9' && i > 0:
		case ch >= 'a' && ch <= 'z':
		default:
			return false
		}
	}
	return ref != ""
}

// Token resolves the configured secret reference to its value.
//
// It is deliberately the only accessor: the token exists as a local variable
// inside a request that needs it and nowhere else in the process.
func (r Repository) Token() (string, bool) {
	if r.AccessToken != "" {
		return r.AccessToken, true
	}
	if r.AuthSecretRef == "" {
		return "", false
	}
	value, ok := os.LookupEnv(r.AuthSecretRef)
	if !ok || value == "" {
		return "", false
	}
	return value, true
}

// Normalize fills the defaults a caller may reasonably omit.
func (r Repository) Normalize() Repository {
	r.Name = strings.TrimSpace(r.Name)
	r.URL = strings.TrimRight(strings.TrimSpace(r.URL), "/")
	r.URL = strings.TrimSuffix(r.URL, ".git")
	r.ProjectIdentifier = strings.Trim(strings.TrimSpace(r.ProjectIdentifier), "/")
	// The project is the URL's path on both GitHub and GitLab, so a person
	// who pasted the URL has already said it.
	if r.ProjectIdentifier == "" && r.Provider.Hosted() {
		if parsed, err := url.Parse(r.URL); err == nil {
			r.ProjectIdentifier = strings.Trim(parsed.Path, "/")
		}
	}
	if r.Name == "" && r.ProjectIdentifier != "" {
		r.Name = r.ProjectIdentifier
	}
	r.AccessToken = strings.TrimSpace(r.AccessToken)
	r.LocalPath = strings.TrimRight(strings.TrimSpace(r.LocalPath), "/")
	if r.DefaultBranch == "" {
		r.DefaultBranch = "main"
	}
	if r.Status == "" {
		r.Status = StatusPending
	}
	r.HasToken = r.AccessToken != ""
	services := make([]string, 0, len(r.Services))
	seen := map[string]struct{}{}
	for _, service := range r.Services {
		service = strings.TrimSpace(service)
		if service == "" {
			continue
		}
		if _, dup := seen[service]; dup {
			continue
		}
		seen[service] = struct{}{}
		services = append(services, service)
	}
	r.Services = services
	return r
}

// Serves reports whether this repository builds the named runtime service.
func (r Repository) Serves(service string) bool {
	for _, candidate := range r.Services {
		if strings.EqualFold(candidate, service) {
			return true
		}
	}
	return false
}

// Links are the four navigations section 26 of the product spec asks for at
// every suspicious line. Empty strings mean "this provider has no web UI",
// which the console renders as plain text rather than a dead link.
type Links struct {
	File   string `json:"file,omitempty"`
	Blame  string `json:"blame,omitempty"`
	Commit string `json:"commit,omitempty"`
	Diff   string `json:"diff,omitempty"`
}

// LinksFor builds the navigation links for a location.
//
// ref is the commit or branch the line was seen at; sha, when set, is the
// commit whose page and diff are linked. Both GitHub and GitLab happen to
// share the /blob/, /blame/ and /commit/ path shapes, and the line anchor
// differs only in case, so one builder covers three providers.
func (r Repository) LinksFor(ref, file string, line int, sha string) Links {
	if !r.Provider.Hosted() || r.URL == "" || file == "" {
		return Links{}
	}
	if ref == "" {
		ref = r.DefaultBranch
	}
	base := r.URL
	if r.Provider == ProviderGitLab || r.Provider == ProviderGitLabSelf {
		// GitLab keeps file views under /-/ so they cannot collide with a
		// branch called "blob".
		base += "/-"
	}
	anchor := ""
	if line > 0 {
		anchor = fmt.Sprintf("#L%d", line)
	}
	links := Links{
		File:  fmt.Sprintf("%s/blob/%s/%s%s", base, ref, file, anchor),
		Blame: fmt.Sprintf("%s/blame/%s/%s%s", base, ref, file, anchor),
	}
	if sha != "" {
		links.Commit = fmt.Sprintf("%s/commit/%s", base, sha)
		links.Diff = fmt.Sprintf("%s/commit/%s#%s", base, sha, file)
	}
	return links
}

// filepathIsAbs accepts a Windows path as absolute too, for an API run on a
// developer's machine against a local clone.
func filepathIsAbs(p string) bool {
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}
