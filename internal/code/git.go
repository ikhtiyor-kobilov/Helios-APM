package code

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// The Git layer.
//
// It shells out to `git` rather than reimplementing it. A working tree is
// required anyway — the parsers read files — `git` is the reference
// implementation of blame and rename detection, and a second implementation of
// "who wrote this line" is a second answer to a question an incident review
// cannot have two answers to.
//
// Everything goes through the Git interface so the indexer and the correlation
// engine can be tested without a repository on disk.

// Commit is one commit, with the files it touched when that was asked for.
type Commit struct {
	SHA     string       `json:"sha"`
	Short   string       `json:"short_sha"`
	Author  string       `json:"author"`
	Email   string       `json:"email,omitempty"`
	When    time.Time    `json:"timestamp"`
	Subject string       `json:"message"`
	Body    string       `json:"body,omitempty"`
	Branch  string       `json:"branch,omitempty"`
	Files   []FileChange `json:"files,omitempty"`
}

// FileChange is one file's part in a commit or a diff.
type FileChange struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	// Status is git's letter: A, M, D, R.
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
}

// Touches reports whether the change covers a line, using the hunks when they
// are known and the file identity otherwise.
func (f FileChange) Touches(file string) bool {
	return f.Path == file || f.OldPath == file
}

// Hunk is one contiguous change in a diff.
type Hunk struct {
	File     string     `json:"file"`
	OldStart int        `json:"old_start"`
	OldLines int        `json:"old_lines"`
	NewStart int        `json:"new_start"`
	NewLines int        `json:"new_lines"`
	Lines    []DiffLine `json:"lines,omitempty"`
}

// Covers reports whether a line number in the new file falls inside the hunk.
// It is how "the changed code" and "the runtime hotspot" are compared.
func (h Hunk) Covers(line int) bool {
	return line >= h.NewStart && line < h.NewStart+maxInt(h.NewLines, 1)
}

// DiffLine is one line of a hunk. Op is ' ', '+' or '-'.
type DiffLine struct {
	Op   string `json:"op"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text"`
}

// BlameLine is one line's provenance.
type BlameLine struct {
	Line    int       `json:"line"`
	SHA     string    `json:"sha"`
	Author  string    `json:"author"`
	When    time.Time `json:"timestamp"`
	Summary string    `json:"message"`
	Text    string    `json:"text,omitempty"`
}

// LogOptions bounds a history query. Every field is optional.
type LogOptions struct {
	Ref   string
	Since time.Time
	Until time.Time
	Path  string
	Limit int
	// WithFiles asks for the changed-file list per commit, which costs a
	// numstat per commit and is only worth it for the few commits around an
	// incident.
	WithFiles bool
}

// Git is the repository access the rest of the package needs.
type Git interface {
	Resolve(ctx context.Context, ref string) (string, error)
	Log(ctx context.Context, opts LogOptions) ([]Commit, error)
	Show(ctx context.Context, sha string) (Commit, error)
	Diff(ctx context.Context, from, to string, paths ...string) ([]Hunk, error)
	ChangedFiles(ctx context.Context, from, to string) ([]FileChange, error)
	Blame(ctx context.Context, ref, file string, start, end int) ([]BlameLine, error)
	ListFiles(ctx context.Context, ref string) ([]string, error)
	ReadFile(ctx context.Context, ref, file string) ([]byte, error)
}

// CLI runs git in a working tree.
type CLI struct {
	Dir     string
	Timeout time.Duration
}

// NewCLI returns a Git backed by the git binary in dir.
func NewCLI(dir string) *CLI { return &CLI{Dir: dir, Timeout: 30 * time.Second} }

// The field separator for the custom log format. A unit separator cannot
// appear in a commit message, unlike every printable character somebody has
// eventually used in one.
const (
	fieldSep  = "\x1f"
	recordSep = "\x1e"
	// The separator leads each record rather than trailing it. With
	// --numstat, git prints the stat block *after* the formatted record, so a
	// trailing separator would file every commit's stats under the next
	// commit — which is the kind of off-by-one that makes a deployment
	// correlation blame the wrong change.
	logFormat = recordSep + "%H" + fieldSep + "%h" + fieldSep + "%an" + fieldSep + "%ae" +
		fieldSep + "%aI" + fieldSep + "%s" + fieldSep + "%b"
)

func (c *CLI) run(ctx context.Context, args ...string) ([]byte, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = c.Dir
	// A repository the platform did not clone is somebody else's working tree,
	// and git will happily read that user's config, hooks and pagers. None of
	// those are wanted here, and a pager would hang the command outright.
	cmd.Env = []string{"GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "HOME=" + c.Dir, "PATH=/usr/bin:/bin:/usr/local/bin"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// Resolve turns a ref into a commit SHA.
func (c *CLI) Resolve(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	out, err := c.run(ctx, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Log returns commits newest first.
func (c *CLI) Log(ctx context.Context, opts LogOptions) ([]Commit, error) {
	args := []string{"log", "--format=" + logFormat, "--date=iso-strict"}
	if opts.Limit > 0 {
		args = append(args, "-n", strconv.Itoa(opts.Limit))
	}
	if !opts.Since.IsZero() {
		args = append(args, "--since="+opts.Since.UTC().Format(time.RFC3339))
	}
	if !opts.Until.IsZero() {
		args = append(args, "--until="+opts.Until.UTC().Format(time.RFC3339))
	}
	if opts.WithFiles {
		args = append(args, "--numstat")
	}
	ref := opts.Ref
	if ref == "" {
		ref = "HEAD"
	}
	args = append(args, ref)
	if opts.Path != "" {
		args = append(args, "--", opts.Path)
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parseLog(string(out)), nil
}

func parseLog(out string) []Commit {
	commits := []Commit{}
	for _, record := range strings.Split(out, recordSep) {
		if strings.TrimSpace(record) == "" {
			continue
		}
		fields := strings.Split(record, fieldSep)
		if len(fields) < 6 {
			continue
		}
		when, _ := time.Parse(time.RFC3339, strings.TrimSpace(fields[4]))
		commit := Commit{
			SHA: strings.TrimSpace(fields[0]), Short: strings.TrimSpace(fields[1]),
			Author: fields[2], Email: fields[3], When: when, Subject: fields[5],
		}
		if len(fields) > 6 {
			commit.Body, commit.Files = splitBodyAndStats(fields[6])
		}
		commits = append(commits, commit)
	}
	return commits
}

// splitBodyAndStats separates a commit body from the --numstat block that
// follows it. The block is recognised by its shape rather than by position,
// because a commit message can contain anything, including tabs.
func splitBodyAndStats(tail string) (string, []FileChange) {
	lines := strings.Split(tail, "\n")
	cut := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if numstatLine(line) {
			cut = i
			continue
		}
		break
	}
	body := strings.TrimSpace(strings.Join(lines[:cut], "\n"))
	return body, parseNumstat(strings.Join(lines[cut:], "\n"))
}

// numstatLine reports whether a line is `<added>\t<deleted>\t<path>`.
func numstatLine(line string) bool {
	fields := strings.Split(line, "\t")
	if len(fields) != 3 {
		return false
	}
	for _, count := range fields[:2] {
		if count == "-" {
			continue
		}
		if _, err := strconv.Atoi(count); err != nil {
			return false
		}
	}
	return fields[2] != ""
}

func parseNumstat(block string) []FileChange {
	var files []FileChange
	for _, line := range strings.Split(block, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 3 {
			continue
		}
		added, errAdded := strconv.Atoi(fields[0])
		deleted, errDeleted := strconv.Atoi(fields[1])
		if errAdded != nil && fields[0] != "-" {
			continue
		}
		if errDeleted != nil && fields[1] != "-" {
			continue
		}
		files = append(files, FileChange{Path: fields[2], Status: "M", Added: added, Deleted: deleted})
	}
	return files
}

// Show returns one commit with its file list.
func (c *CLI) Show(ctx context.Context, sha string) (Commit, error) {
	commits, err := c.Log(ctx, LogOptions{Ref: sha, Limit: 1, WithFiles: true})
	if err != nil {
		return Commit{}, err
	}
	if len(commits) == 0 {
		return Commit{}, fmt.Errorf("commit %s not found", sha)
	}
	return commits[0], nil
}

// ChangedFiles lists what differs between two refs, with renames detected.
func (c *CLI) ChangedFiles(ctx context.Context, from, to string) ([]FileChange, error) {
	out, err := c.run(ctx, "diff", "--name-status", "-M", from, to)
	if err != nil {
		return nil, err
	}
	var files []FileChange
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		change := FileChange{Status: fields[0][:1], Path: fields[len(fields)-1]}
		if change.Status == "R" && len(fields) == 3 {
			change.OldPath = fields[1]
		}
		files = append(files, change)
	}
	return files, nil
}

// Diff returns the hunks between two refs.
func (c *CLI) Diff(ctx context.Context, from, to string, paths ...string) ([]Hunk, error) {
	args := []string{"diff", "--unified=3", "--no-color", from, to}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return ParseDiff(string(out)), nil
}

// ParseDiff turns unified diff text into hunks. Exported because the
// correlation engine is tested against fixed diffs.
func ParseDiff(out string) []Hunk {
	hunks := []Hunk{}
	file := ""
	var current *Hunk
	newLine := 0
	flush := func() {
		if current != nil {
			hunks = append(hunks, *current)
			current = nil
		}
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			file = ""
		case strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimPrefix(line, "+++ b/")
		case strings.HasPrefix(line, "@@"):
			flush()
			hunk := parseHunkHeader(line)
			hunk.File = file
			current = &hunk
			newLine = hunk.NewStart
		case current == nil:
			continue
		case strings.HasPrefix(line, "+"):
			current.Lines = append(current.Lines, DiffLine{Op: "+", Line: newLine, Text: line[1:]})
			newLine++
		case strings.HasPrefix(line, "-"):
			current.Lines = append(current.Lines, DiffLine{Op: "-", Text: line[1:]})
		case strings.HasPrefix(line, " "):
			current.Lines = append(current.Lines, DiffLine{Op: " ", Line: newLine, Text: line[1:]})
			newLine++
		}
	}
	flush()
	return hunks
}

func parseHunkHeader(line string) Hunk {
	// @@ -12,7 +12,9 @@ func Charge()
	hunk := Hunk{}
	body := line
	if idx := strings.Index(body[2:], "@@"); idx >= 0 {
		body = body[2 : idx+2]
	}
	for _, part := range strings.Fields(body) {
		if len(part) < 2 {
			continue
		}
		start, count := part[1:], 1
		if from, to, found := strings.Cut(part[1:], ","); found {
			start = from
			if parsed, err := strconv.Atoi(to); err == nil {
				count = parsed
			}
		}
		value, err := strconv.Atoi(start)
		if err != nil {
			continue
		}
		switch part[0] {
		case '-':
			hunk.OldStart, hunk.OldLines = value, count
		case '+':
			hunk.NewStart, hunk.NewLines = value, count
		}
	}
	return hunk
}

// Blame returns the provenance of a line range.
func (c *CLI) Blame(ctx context.Context, ref, file string, start, end int) ([]BlameLine, error) {
	if ref == "" {
		ref = "HEAD"
	}
	args := []string{"blame", "--line-porcelain"}
	if start > 0 && end >= start {
		args = append(args, "-L", fmt.Sprintf("%d,%d", start, end))
	}
	args = append(args, ref, "--", file)
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parseBlame(string(out)), nil
}

func parseBlame(out string) []BlameLine {
	lines := []BlameLine{}
	current := BlameLine{}
	open := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "\t"):
			if open {
				current.Text = strings.TrimPrefix(line, "\t")
				lines = append(lines, current)
				open = false
			}
		case strings.HasPrefix(line, "author "):
			current.Author = strings.TrimPrefix(line, "author ")
		case strings.HasPrefix(line, "author-time "):
			seconds, err := strconv.ParseInt(strings.TrimPrefix(line, "author-time "), 10, 64)
			if err == nil {
				current.When = time.Unix(seconds, 0).UTC()
			}
		case strings.HasPrefix(line, "summary "):
			current.Summary = strings.TrimPrefix(line, "summary ")
		default:
			fields := strings.Fields(line)
			// The header of a porcelain block: <sha> <old> <new> [<count>].
			if len(fields) >= 3 && len(fields[0]) == 40 {
				number, err := strconv.Atoi(fields[2])
				if err != nil {
					continue
				}
				current = BlameLine{SHA: fields[0], Line: number}
				open = true
			}
		}
	}
	return lines
}

// ListFiles lists the tracked files at a ref.
func (c *CLI) ListFiles(ctx context.Context, ref string) ([]string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	out, err := c.run(ctx, "ls-tree", "-r", "--name-only", ref)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// ReadFile returns a file's contents at a ref.
func (c *CLI) ReadFile(ctx context.Context, ref, file string) ([]byte, error) {
	if ref == "" {
		ref = "HEAD"
	}
	return c.run(ctx, "show", ref+":"+file)
}
