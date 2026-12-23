package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/helios-io/helios/internal/causal"
)

// ReasonNoKey says the failing line passes its key through a variable, so the
// code holds no key to look for.
const ReasonNoKey = "no_key"

const (
	// maxSearchFiles and maxSearchBytes bound what one search reads: the
	// request that asks is one page load, not a code indexer.
	maxSearchFiles = 2000
	maxSearchBytes = 64 << 20
	// maxWrites bounds the lines one search returns.
	maxWrites = 20
	// maxText bounds one returned line.
	maxText = 240
)

// KeyWrites is what a service's code says about who writes the key a cache
// read failed on.
//
// WRONGTYPE names no key, and the instrumentation replaces key names in the
// statement with `?`, so the telemetry stops at "a SET in POST /checkout". The
// failing line itself still says which key it reads: `f"product:{pid}"`. Any
// line that writes that same key with a command storing another type is the
// write that broke it, and that is a fact read from the code, not a guess.
type KeyWrites struct {
	// Reason is why the code could not be searched; empty when it was.
	Reason string `json:"reason,omitempty"`
	// Key is the failing read's key with each interpolated part as `*`:
	// `product:*`.
	Key    string      `json:"key,omitempty"`
	Writes []CodeWrite `json:"writes"`
	// Files is how many files were searched; Partial says the search stopped
	// at its limit before reading them all.
	Files   int  `json:"files"`
	Partial bool `json:"partial,omitempty"`
}

// CodeWrite is one line that writes the key.
type CodeWrite struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Command string `json:"command"`
	Text    string `json:"text"`
}

// KeyWrites reads the key that line of file passes to the read command, then
// lists the lines of the service's code that write the same key with one of
// the write commands. The commands are method names in every client: redis-py
// `cache.set(`, ioredis `redis.set(`, node-redis `client.hSet(`, go-redis
// `rdb.Set(ctx,`.
func (r *Reader) KeyWrites(ctx context.Context, service, version, file string, line int, read string, writes []string) KeyWrites {
	repo, ok := r.repos[service]
	if !ok {
		return KeyWrites{Reason: ReasonNotConfigured}
	}
	repo, reason := repo.at(version)
	if reason != "" {
		return KeyWrites{Reason: reason}
	}
	failing, body, reason := r.load(ctx, repo, file)
	if reason != "" {
		return KeyWrites{Reason: reason}
	}
	text, ok := lineOf(body, line)
	if !ok {
		return KeyWrites{Reason: ReasonNotFound}
	}
	key := keyOf(text, callPattern([]string{read}))
	if key == "" {
		return KeyWrites{Reason: ReasonNoKey}
	}
	found := KeyWrites{Key: key, Writes: []CodeWrite{}}
	if len(writes) == 0 {
		return found
	}
	pattern := callPattern(writes)
	files, partial, err := r.codeFiles(ctx, repo, path.Ext(failing), literalPart(key))
	if err != nil {
		return KeyWrites{Reason: ReasonUnreadable}
	}
	found.Partial = partial
	term := []byte(literalPart(key))
	scanned := 0
	for _, name := range files {
		if ctx.Err() != nil || scanned >= maxSearchBytes {
			found.Partial = true
			break
		}
		content, err := r.readFile(ctx, repo, name)
		if err != nil || !utf8.Valid(content) {
			continue
		}
		scanned += len(content)
		found.Files++
		if !bytes.Contains(content, term) {
			continue
		}
		for number, source := range strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n") {
			command, ok := writeOf(source, key, pattern)
			if !ok {
				continue
			}
			found.Writes = append(found.Writes, CodeWrite{
				Path: name, Line: number + 1, Command: command, Text: shorten(causal.RedactText(strings.TrimSpace(source))),
			})
			if len(found.Writes) == maxWrites {
				found.Partial = true
				return found
			}
		}
	}
	return found
}

func lineOf(body []byte, line int) (string, bool) {
	if !utf8.Valid(body) {
		return "", false
	}
	all := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	if line < 1 || line > len(all) {
		return "", false
	}
	return all[line-1], true
}

func shorten(text string) string {
	if utf8.RuneCountInString(text) <= maxText {
		return text
	}
	return string([]rune(text)[:maxText]) + "…"
}

// callPattern matches a call of any of the commands as a method: `.set(`,
// `.hSet(`, `.HGetAll(`. The command is the first group.
func callPattern(commands []string) *regexp.Regexp {
	quoted := make([]string, 0, len(commands))
	for _, command := range commands {
		quoted = append(quoted, regexp.QuoteMeta(command))
	}
	return regexp.MustCompile(`(?i)\.(` + strings.Join(quoted, "|") + `)\s*\(`)
}

// keyOf is the key the first call matching pattern passes, as a template.
func keyOf(text string, pattern *regexp.Regexp) string {
	for _, match := range pattern.FindAllStringIndex(text, -1) {
		if literal, ok := firstLiteral(text[match[1]:]); ok {
			if key := templateOf(literal); key != "" {
				return key
			}
		}
	}
	return ""
}

// writeOf says whether the line calls one of the write commands with key, and
// with which.
func writeOf(text, key string, pattern *regexp.Regexp) (string, bool) {
	for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
		literal, ok := firstLiteral(text[match[1]:])
		if ok && sameKey(templateOf(literal), key) {
			return strings.ToUpper(text[match[2]:match[3]]), true
		}
	}
	return "", false
}

// sameKey compares two templates, a trailing `*` optional on either side:
// `"product:" + id` reads as `product:`, `f"product:{id}"` as `product:*`.
func sameKey(a, b string) bool {
	return a != "" && strings.TrimSuffix(a, "*") == strings.TrimSuffix(b, "*")
}

// firstLiteral is the first string literal among a call's arguments; rest
// starts just after the call's opening parenthesis. A literal after the call
// closes belongs to something else.
func firstLiteral(rest string) (string, bool) {
	depth := 1
	for i := 0; i < len(rest); i++ {
		switch c := rest[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return "", false
			}
		case '"', '\'', '`':
			for j := i + 1; j < len(rest); j++ {
				switch rest[j] {
				case '\\':
					j++
				case c:
					return rest[i+1 : j], true
				}
			}
			return "", false
		}
	}
	return "", false
}

// placeholder is an interpolated part of a key: `{pid}`, `${id}`, `#{id}`,
// `%s`, `%(id)s`.
var placeholder = regexp.MustCompile(`[$#]?\{[^}]*\}|%(\([^)]*\))?[-+ #0-9.]*[a-zA-Z]`)

// templateOf turns a key literal into its template, every interpolated part a
// `*`. A literal with fewer than two fixed characters names no key anybody
// could look for.
func templateOf(literal string) string {
	template := placeholder.ReplaceAllString(literal, "*")
	for strings.Contains(template, "**") {
		template = strings.ReplaceAll(template, "**", "*")
	}
	if len(strings.ReplaceAll(template, "*", "")) < 2 || strings.ContainsAny(template, " \t") {
		return ""
	}
	return template
}

// literalPart is the template's longest fixed run, the text to search for.
func literalPart(template string) string {
	longest := ""
	for _, part := range strings.Split(template, "*") {
		if len(part) > len(longest) {
			longest = part
		}
	}
	return longest
}

// skipDirs are directories of other people's code and of build output.
var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "venv": true, "site-packages": true,
	"__pycache__": true, "dist": true, "build": true, "target": true,
}

// codeFiles lists the files to search: those with the failing file's
// extension. A directory is walked through os.Root; GitLab is asked which
// files contain term.
func (r *Reader) codeFiles(ctx context.Context, repo Repo, ext, term string) ([]string, bool, error) {
	if repo.Dir != "" {
		return walkDir(ctx, repo.Dir, ext)
	}
	return r.searchGitLab(ctx, repo, ext, term)
}

var errEnough = errors.New("source: search limit")

func walkDir(ctx context.Context, dir, ext string) ([]string, bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()

	files := []string{}
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		base := entry.Name()
		if entry.IsDir() {
			if name != "." && (strings.HasPrefix(base, ".") || skipDirs[base]) {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || path.Ext(base) != ext || strings.HasPrefix(base, ".") || secretLooking(base) {
			return nil
		}
		if len(files) == maxSearchFiles {
			return errEnough
		}
		files = append(files, name)
		return nil
	})
	switch {
	case errors.Is(err, errEnough):
		return files, true, nil
	case err != nil:
		return nil, false, err
	}
	return files, false, nil
}

// searchGitLab asks GitLab's blob search for the files that contain term,
// inside the service's path.
func (r *Reader) searchGitLab(ctx context.Context, repo Repo, ext, term string) ([]string, bool, error) {
	const perPage = 100
	address := fmt.Sprintf("%s/api/v4/projects/%s/search?scope=blobs&search=%s&ref=%s&per_page=%d",
		strings.TrimRight(repo.GitLab, "/"), url.PathEscape(repo.Project), url.QueryEscape(term), url.QueryEscape(repo.Ref), perPage)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, false, err
	}
	if r.token != "" {
		request.Header.Set("PRIVATE-TOKEN", r.token)
	}
	response, err := r.http.Do(request)
	if err != nil {
		return nil, false, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("source: gitlab search answered %d", response.StatusCode)
	}
	var blobs []struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxFile)).Decode(&blobs); err != nil {
		return nil, false, err
	}

	prefix := strings.Trim(repo.Path, "/")
	if prefix != "" {
		prefix += "/"
	}
	seen := map[string]bool{}
	files := []string{}
	for _, blob := range blobs {
		name, ok := strings.CutPrefix(blob.Path, prefix)
		if !ok || seen[name] || path.Ext(name) != ext || secretLooking(path.Base(name)) {
			continue
		}
		if candidates, ok := candidatesOf(name); !ok || candidates[0] != name {
			continue
		}
		seen[name] = true
		files = append(files, name)
	}
	return files, len(blobs) == perPage, nil
}
