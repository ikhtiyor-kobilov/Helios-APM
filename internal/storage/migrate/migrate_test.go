package migrate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestParse_OrdersByVersionNotFilename(t *testing.T) {
	// Lexical order would put 010 before 9. Version order must win.
	fsys := fstest.MapFS{
		"010_ten.sql":  {Data: []byte("SELECT 10;")},
		"009_nine.sql": {Data: []byte("SELECT 9;")},
		"001_one.sql":  {Data: []byte("SELECT 1;")},
	}

	got, err := Parse(fsys)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []int{1, 9, 10}
	if len(got) != len(want) {
		t.Fatalf("got %d migrations, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Version != w {
			t.Errorf("migration %d: version = %d, want %d", i, got[i].Version, w)
		}
	}
}

func TestParse_ExtractsNameFromFilename(t *testing.T) {
	fsys := fstest.MapFS{
		"004_service_edges.sql": {Data: []byte("SELECT 1;")},
	}

	got, err := Parse(fsys)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got[0].Name != "service_edges" {
		t.Errorf("Name = %q, want %q", got[0].Name, "service_edges")
	}
}

func TestParse_RejectsDuplicateVersions(t *testing.T) {
	fsys := fstest.MapFS{
		"002_a.sql": {Data: []byte("SELECT 1;")},
		"002_b.sql": {Data: []byte("SELECT 2;")},
	}

	if _, err := Parse(fsys); err == nil {
		t.Fatal("Parse succeeded on duplicate versions, want error")
	}
}

func TestParse_RejectsMalformedFilename(t *testing.T) {
	for _, name := range []string{"spans.sql", "abc_spans.sql", "_spans.sql"} {
		fsys := fstest.MapFS{name: {Data: []byte("SELECT 1;")}}
		if _, err := Parse(fsys); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", name)
		}
	}
}

func TestParse_IgnoresNonSQLFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"001_one.sql": {Data: []byte("SELECT 1;")},
		"README.md":   {Data: []byte("not sql")},
	}

	got, err := Parse(fsys)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d migrations, want 1", len(got))
	}
}

func TestSplitStatements(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "single statement without trailing semicolon",
			in:   "CREATE TABLE t (a Int8)",
			want: []string{"CREATE TABLE t (a Int8)"},
		},
		{
			name: "two statements",
			in:   "SELECT 1;\nSELECT 2;",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "semicolon inside a single-quoted literal is not a separator",
			in:   "SELECT 'a;b'; SELECT 2;",
			want: []string{"SELECT 'a;b'", "SELECT 2"},
		},
		{
			name: "escaped quote inside a literal",
			in:   `SELECT 'it''s;fine'; SELECT 2;`,
			want: []string{`SELECT 'it''s;fine'`, "SELECT 2"},
		},
		{
			name: "backslash-escaped quote inside a literal",
			in:   `SELECT 'a\';b'; SELECT 2;`,
			want: []string{`SELECT 'a\';b'`, "SELECT 2"},
		},
		{
			name: "line comment containing a semicolon is stripped",
			in:   "-- drop this; and this\nSELECT 1;",
			want: []string{"SELECT 1"},
		},
		{
			name: "trailing line comment does not create an empty statement",
			in:   "SELECT 1; -- done\n",
			want: []string{"SELECT 1"},
		},
		{
			name: "block comment containing a semicolon is stripped",
			in:   "/* a; b */ SELECT 1;",
			want: []string{"SELECT 1"},
		},
		{
			name: "blank statements between semicolons are dropped",
			in:   "SELECT 1;;\n\n;SELECT 2;",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "comment-only input yields nothing",
			in:   "-- nothing here\n/* nor here */\n",
			want: nil,
		},
		{
			name: "dollar-quoted body keeps its semicolons",
			in:   "CREATE FUNCTION f() AS $$ BEGIN; END; $$; SELECT 1;",
			want: []string{"CREATE FUNCTION f() AS $$ BEGIN; END; $$", "SELECT 1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitStatements(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d statements %q, want %d %q",
					len(got), got, len(tt.want), tt.want)
			}
			for i := range got {
				if strings.TrimSpace(got[i]) != strings.TrimSpace(tt.want[i]) {
					t.Errorf("statement %d:\n got %q\nwant %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParse_SplitsMultiStatementFile(t *testing.T) {
	fsys := fstest.MapFS{
		"001_two.sql": {Data: []byte("CREATE TABLE a (x Int8);\nCREATE TABLE b (y Int8);")},
	}

	got, err := Parse(fsys)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got[0].Statements) != 2 {
		t.Fatalf("got %d statements, want 2: %q", len(got[0].Statements), got[0].Statements)
	}
}

func TestParse_RejectsEmptyMigration(t *testing.T) {
	fsys := fstest.MapFS{
		"001_empty.sql": {Data: []byte("-- only a comment\n")},
	}

	if _, err := Parse(fsys); err == nil {
		t.Fatal("Parse succeeded on a migration with no statements, want error")
	}
}

func TestMigration_Checksum_IsStableAndContentSensitive(t *testing.T) {
	a := Migration{Version: 1, Name: "x", Statements: []string{"SELECT 1"}}
	b := Migration{Version: 1, Name: "x", Statements: []string{"SELECT 1"}}
	c := Migration{Version: 1, Name: "x", Statements: []string{"SELECT 2"}}

	if a.Checksum() != b.Checksum() {
		t.Error("identical migrations produced different checksums")
	}
	if a.Checksum() == c.Checksum() {
		t.Error("different migrations produced the same checksum")
	}
	if len(a.Checksum()) != 64 {
		t.Errorf("checksum length = %d, want 64 hex chars", len(a.Checksum()))
	}
}
