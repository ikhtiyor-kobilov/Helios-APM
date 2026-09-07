package code

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// newTestRepo builds a real repository, because the point of this layer is
// that it agrees with git rather than with a mock of it.
func newTestRepo(t *testing.T) *CLI {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
			"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	run("init", "-q", "-b", "main")
	write("pay/client.go", "package pay\n\nfunc Charge() {\n\tclient.execute(request)\n}\n")
	run("add", ".")
	run("commit", "-q", "-m", "feat: charge")
	write("pay/client.go", "package pay\n\nfunc Charge() {\n\tclient.execute(request, 3000)\n}\n")
	run("add", ".")
	run("commit", "-q", "-m", "fix: bound the payment call")

	cli := NewCLI(dir)
	// The CLI pins HOME at the repository so a developer's global config
	// cannot change what the tests see; the repository has no config of its
	// own, which is what we want to assert against.
	return cli
}

func TestGitCLIAgainstARealRepository(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	head, err := repo.Resolve(ctx, "HEAD")
	if err != nil || len(head) != 40 {
		t.Fatalf("Resolve = %q, %v", head, err)
	}

	commits, err := repo.Log(ctx, LogOptions{Limit: 10, WithFiles: true})
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("commits = %d", len(commits))
	}
	newest := commits[0]
	if newest.Subject != "fix: bound the payment call" || newest.Author != "Ada" {
		t.Fatalf("newest commit = %+v", newest)
	}
	if newest.When.IsZero() || time.Since(newest.When) > time.Hour {
		t.Fatalf("commit timestamp = %v", newest.When)
	}
	if len(newest.Files) != 1 || newest.Files[0].Path != "pay/client.go" {
		t.Fatalf("files = %+v", newest.Files)
	}

	changed, err := repo.ChangedFiles(ctx, commits[1].SHA, commits[0].SHA)
	if err != nil {
		t.Fatalf("ChangedFiles: %v", err)
	}
	if len(changed) != 1 || !changed[0].Touches("pay/client.go") {
		t.Fatalf("changed = %+v", changed)
	}

	hunks, err := repo.Diff(ctx, commits[1].SHA, commits[0].SHA, "pay/client.go")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(hunks) != 1 {
		t.Fatalf("hunks = %+v", hunks)
	}
	if !hunks[0].Covers(4) {
		t.Fatalf("hunk does not cover the changed line: %+v", hunks[0])
	}
	added := ""
	for _, line := range hunks[0].Lines {
		if line.Op == "+" {
			added = line.Text
		}
	}
	if added != "\tclient.execute(request, 3000)" {
		t.Fatalf("added line = %q", added)
	}

	blame, err := repo.Blame(ctx, "HEAD", "pay/client.go", 4, 4)
	if err != nil {
		t.Fatalf("Blame: %v", err)
	}
	if len(blame) != 1 {
		t.Fatalf("blame = %+v", blame)
	}
	if blame[0].Line != 4 || blame[0].Author != "Ada" || blame[0].Summary != "fix: bound the payment call" {
		t.Fatalf("blame line = %+v", blame[0])
	}

	files, err := repo.ListFiles(ctx, "HEAD")
	if err != nil || len(files) != 1 || files[0] != "pay/client.go" {
		t.Fatalf("ListFiles = %v, %v", files, err)
	}
	body, err := repo.ReadFile(ctx, "HEAD", "pay/client.go")
	if err != nil || len(body) == 0 {
		t.Fatalf("ReadFile: %v", err)
	}
}

func TestParseDiffTracksNewFileLineNumbers(t *testing.T) {
	const diff = `diff --git a/pay/client.go b/pay/client.go
index 111..222 100644
--- a/pay/client.go
+++ b/pay/client.go
@@ -10,6 +10,7 @@ func Charge() {
 	prepare()
-	client.execute(request)
+	client.execute(request, 3000)
+	metrics.Count()
 	finish()
`
	hunks := ParseDiff(diff)
	if len(hunks) != 1 {
		t.Fatalf("hunks = %+v", hunks)
	}
	hunk := hunks[0]
	if hunk.File != "pay/client.go" || hunk.NewStart != 10 || hunk.NewLines != 7 {
		t.Fatalf("hunk header parsed wrong: %+v", hunk)
	}
	if !hunk.Covers(12) || hunk.Covers(30) {
		t.Fatalf("coverage wrong: %+v", hunk)
	}
	// The added lines must carry their line numbers in the new file, because
	// that is what a runtime hotspot is compared against.
	numbers := []int{}
	for _, line := range hunk.Lines {
		if line.Op == "+" {
			numbers = append(numbers, line.Line)
		}
	}
	if len(numbers) != 2 || numbers[0] != 11 || numbers[1] != 12 {
		t.Fatalf("added line numbers = %v", numbers)
	}
}
