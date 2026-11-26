// Package source reads the lines around a failure from the service's own code.
//
// A stack trace says `app.py:48`. It does not carry the line, let alone the
// fifty around it, so HELIOS has to be told where each service's code lives.
// That is a map, configured by the operator, from service name to a directory
// or a GitLab project. A service with no entry shows its stack and no code, and
// the console says how to connect it.
//
// The file name comes from telemetry, which anyone with an ingest key can write.
// So it decides nothing but a path below a root the operator named: `..` and
// dotted segments are refused, secret-looking files are refused, and a directory
// is opened through os.Root, which will not follow a link out of itself.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/helios-io/helios/internal/causal"
)

const (
	// Context is how many lines are shown either side of the failing one.
	Context = 50
	// maxFile bounds what is read. Nobody debugs a generated file by reading it,
	// and a telemetry-supplied name must not be able to make the API read much.
	maxFile = 1 << 20
	// maxSegments bounds the suffixes tried for one name.
	maxSegments = 12
)

// Repo is where one service's code lives. Exactly one of Dir and Project is set.
type Repo struct {
	// Dir is a directory on the API's own file system.
	Dir string `json:"dir,omitempty"`
	// GitLab is the instance's base URL, Project its numeric id or group/name.
	GitLab  string `json:"gitlab,omitempty"`
	Project string `json:"project,omitempty"`
	// Ref is the branch, tag or commit to read. Default: main.
	Ref string `json:"ref,omitempty"`
	// Path is the service's directory inside the project, in a monorepo.
	Path string `json:"path,omitempty"`
}

// Excerpt is the lines around one line of one file.
type Excerpt struct {
	// Available is false when the code could not be read, and Reason says why.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Path is the file found, relative to the service's root.
	Path string `json:"path,omitempty"`
	// Line is the line asked about; Start is the number of Lines[0].
	Line  int      `json:"line,omitempty"`
	Start int      `json:"start,omitempty"`
	Lines []string `json:"lines,omitempty"`
}

// Why an excerpt is not available. The console turns each into a sentence.
const (
	ReasonNotConfigured = "not_configured"
	ReasonNotFound      = "not_found"
	ReasonRefused       = "refused"
	ReasonUnreadable    = "unreadable"
)

// Reader reads excerpts. The zero value has no services configured.
type Reader struct {
	repos map[string]Repo
	token string
	http  *http.Client
}

// Parse reads the HELIOS_SOURCE_MAP value: a JSON object from service name to
// Repo. Empty is valid and means no service has its code connected.
func Parse(raw, gitlabToken string) (*Reader, error) {
	reader := &Reader{
		repos: map[string]Repo{},
		token: gitlabToken,
		http: &http.Client{
			Timeout: 5 * time.Second,
			// Go keeps a custom header across a redirect to another host, and this
			// one is a token that reads the code. The API answers without one.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if strings.TrimSpace(raw) == "" {
		return reader, nil
	}
	if err := json.Unmarshal([]byte(raw), &reader.repos); err != nil {
		return nil, fmt.Errorf("HELIOS_SOURCE_MAP is not a JSON object of service to repository: %w", err)
	}
	for service, repo := range reader.repos {
		if (repo.Dir == "") == (repo.GitLab == "" || repo.Project == "") {
			return nil, fmt.Errorf("HELIOS_SOURCE_MAP: %q needs either dir, or gitlab and project", service)
		}
	}
	return reader, nil
}

// Read returns the lines around line of file in the service's code.
func (r *Reader) Read(ctx context.Context, service, file string, line int) Excerpt {
	repo, ok := r.repos[service]
	if !ok {
		return Excerpt{Reason: ReasonNotConfigured}
	}
	path, body, reason := r.load(ctx, repo, file)
	if reason != "" {
		return Excerpt{Reason: reason}
	}
	return excerptOf(path, body, line)
}

// load finds a file named by telemetry in the repository and reads it. The
// reason is empty when it was read.
func (r *Reader) load(ctx context.Context, repo Repo, file string) (string, []byte, string) {
	candidates, ok := candidatesOf(file)
	if !ok {
		return "", nil, ReasonRefused
	}
	for _, candidate := range candidates {
		body, err := r.readFile(ctx, repo, candidate)
		switch {
		case err == nil:
			return candidate, body, ""
		case errors.Is(err, errMissing):
			continue
		default:
			return "", nil, ReasonUnreadable
		}
	}
	return "", nil, ReasonNotFound
}

func (r *Reader) readFile(ctx context.Context, repo Repo, candidate string) ([]byte, error) {
	if repo.Dir != "" {
		return readDir(repo.Dir, candidate)
	}
	return r.readGitLab(ctx, repo, candidate)
}

var errMissing = errors.New("source: no such file")

// candidatesOf lists the paths to try for a name from telemetry, longest first.
//
// A stack carries the path the code ran from, `/app/src/orders/app.py`, and the
// repository has it as `orders/app.py`. Nothing says how much of the front is
// the deployment, so each suffix is tried.
func candidatesOf(file string) ([]string, bool) {
	clean := strings.ReplaceAll(strings.TrimSpace(file), `\`, "/")
	if clean == "" || strings.ContainsRune(clean, 0) {
		return nil, false
	}
	segments := make([]string, 0, 8)
	for _, segment := range strings.Split(clean, "/") {
		switch {
		case segment == "":
		case segment == "..":
			return nil, false
		case strings.HasPrefix(segment, "."):
			return nil, false
		case strings.HasSuffix(segment, ":"):
			// A Windows drive letter is not part of any repository.
		default:
			segments = append(segments, segment)
		}
	}
	if len(segments) == 0 || secretLooking(segments[len(segments)-1]) {
		return nil, false
	}
	if len(segments) > maxSegments {
		segments = segments[len(segments)-maxSegments:]
	}
	out := make([]string, 0, len(segments))
	for i := range segments {
		out = append(out, strings.Join(segments[i:], "/"))
	}
	return out, true
}

// secretLooking refuses the files that hold credentials rather than code. A
// real stack frame is never one of these; a forged one is the only way to ask.
func secretLooking(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".ppk", ".kdbx", ".env", ".tfstate", ".tfvars"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	for _, exact := range []string{"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "credentials", "credentials.json", "secrets.yml", "secrets.yaml", "secrets.json", "secrets.toml"} {
		if lower == exact {
			return true
		}
	}
	return false
}

func readDir(dir, candidate string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	file, err := root.Open(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errMissing
	}
	if info.Size() > maxFile {
		return nil, fmt.Errorf("source: %s is %d bytes", candidate, info.Size())
	}
	return io.ReadAll(io.LimitReader(file, maxFile))
}

func (r *Reader) readGitLab(ctx context.Context, repo Repo, candidate string) ([]byte, error) {
	ref := repo.Ref
	if ref == "" {
		ref = "main"
	}
	full := path.Join(repo.Path, candidate)
	address := fmt.Sprintf("%s/api/v4/projects/%s/repository/files/%s/raw?ref=%s",
		strings.TrimRight(repo.GitLab, "/"), url.PathEscape(repo.Project), url.PathEscape(full), url.QueryEscape(ref))

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if r.token != "" {
		request.Header.Set("PRIVATE-TOKEN", r.token)
	}
	response, err := r.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(response.Body, maxFile))
	case http.StatusNotFound:
		return nil, errMissing
	default:
		return nil, fmt.Errorf("source: gitlab answered %d", response.StatusCode)
	}
}

// excerptOf cuts the window around the line. Its secrets go the way a span's do:
// a connection string in a config module is on the screen otherwise.
func excerptOf(file string, body []byte, line int) Excerpt {
	if !utf8.Valid(body) {
		return Excerpt{Reason: ReasonUnreadable}
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	all := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if line < 1 {
		line = 1
	}
	if line > len(all) {
		// The file moved on since the code that failed. Saying which line is
		// wrong is better than highlighting an unrelated one.
		return Excerpt{Reason: ReasonNotFound}
	}
	start := max(line-Context, 1)
	end := min(line+Context, len(all))
	lines := make([]string, 0, end-start+1)
	for _, source := range all[start-1 : end] {
		lines = append(lines, causal.RedactText(source))
	}
	return Excerpt{Available: true, Path: file, Line: line, Start: start, Lines: lines}
}
