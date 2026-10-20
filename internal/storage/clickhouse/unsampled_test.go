package clickhouse

import (
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/storage/migrate"
)

// Every rollup fed from the spans table has a twin fed from spans_unsampled,
// with the same SELECT. The twin is how a span the tail sampler did not keep
// is still counted: it is written to a Null table that stores nothing, and the
// twins carry it into the same rollups the kept spans reach. A rollup changed
// in a later migration without its twin would quietly go back to counting
// only what the sampler kept — this test is what notices.
func TestEveryRollupFromSpansHasAnUnsampledTwin(t *testing.T) {
	views := finalViews(t)

	var checked []string
	for name, body := range views {
		if strings.HasSuffix(name, "_unsampled") || !readsSpans(body) {
			continue
		}
		// The trace index lists traces somebody can open. A trace the
		// sampler dropped cannot be opened, so it must not be listed.
		if name == "trace_index_mv" {
			continue
		}
		checked = append(checked, name)
		twin, ok := views[name+"_unsampled"]
		if !ok {
			t.Errorf("%s reads helios.spans and has no %s_unsampled twin", name, name)
			continue
		}
		want := normalize(strings.ReplaceAll(strings.Replace(body, name, name+"_unsampled", 1), "helios.spans", "helios.spans_unsampled"))
		if got := normalize(twin); got != want {
			t.Errorf("%s_unsampled differs from %s:\n got: %s\nwant: %s", name, name, got, want)
		}
	}
	sort.Strings(checked)
	if len(checked) < 6 {
		t.Fatalf("checked %v; the parse found fewer span rollups than exist", checked)
	}
}

var (
	createView = regexp.MustCompile(`(?is)^CREATE MATERIALIZED VIEW IF NOT EXISTS helios\.(\w+)`)
	dropView   = regexp.MustCompile(`(?is)^DROP VIEW IF EXISTS helios\.(\w+)`)
	fromSpans  = regexp.MustCompile(`\bhelios\.spans\b(?:[^_]|$)`)
	space      = regexp.MustCompile(`\s+`)
	comment    = regexp.MustCompile(`(?m)--.*$`)
)

func readsSpans(body string) bool { return fromSpans.MatchString(body) }

func normalize(sql string) string {
	return strings.TrimSpace(space.ReplaceAllString(comment.ReplaceAllString(sql, ""), " "))
}

// finalViews replays the migrations' CREATE and DROP VIEW statements in order
// and returns each view's last definition.
func finalViews(t *testing.T) map[string]string {
	t.Helper()
	files, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)

	views := map[string]string{}
	for _, name := range names {
		body, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range migrate.SplitStatements(string(body)) {
			statement = strings.TrimSpace(comment.ReplaceAllString(statement, ""))
			if m := createView.FindStringSubmatch(statement); m != nil {
				views[m[1]] = statement
			} else if m := dropView.FindStringSubmatch(statement); m != nil {
				delete(views, m[1])
			}
		}
	}
	return views
}

// spans_unsampled was created as a copy of spans. A column added to spans
// later must be added to it too, or the writer's insert into it fails.
func TestEverySpansAlterIsRepeatedOnTheUnsampledTable(t *testing.T) {
	files, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	names, _ := fs.Glob(files, "*.sql")
	sort.Strings(names)
	// Columns only: a setting such as the deduplication window has no
	// meaning on a Null table, which stores nothing.
	alterSpans := regexp.MustCompile(`(?is)^ALTER TABLE helios\.spans\s+(ADD|DROP|MODIFY|RENAME|CLEAR|COMMENT) COLUMN`)
	var alters, twins []string
	for _, name := range names {
		if name < "017" {
			continue
		}
		body, _ := fs.ReadFile(files, name)
		for _, statement := range migrate.SplitStatements(string(body)) {
			statement = normalize(statement)
			if alterSpans.MatchString(statement) {
				alters = append(alters, strings.Replace(statement, "helios.spans", "helios.spans_unsampled", 1))
			} else if strings.HasPrefix(statement, "ALTER TABLE helios.spans_unsampled") {
				twins = append(twins, statement)
			}
		}
	}
	for _, want := range alters {
		if !slices.Contains(twins, want) {
			t.Errorf("missing on spans_unsampled: %s", want)
		}
	}
}
