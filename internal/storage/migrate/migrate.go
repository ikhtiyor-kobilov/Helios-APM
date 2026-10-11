// Package migrate parses and applies numbered SQL migrations.
//
// It is deliberately backend-agnostic: ClickHouse and PostgreSQL share the
// parser and the apply loop, and differ only in the small Driver they provide.
// Neither backend gets a DDL transaction (ClickHouse has none), so migrations
// must be written to be individually idempotent — CREATE ... IF NOT EXISTS.
package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Migration is one numbered SQL file, already split into statements.
type Migration struct {
	Version    int
	Name       string
	Statements []string
}

// Checksum identifies the migration's content. Applying a migration records it,
// so an edit to an already-applied file is detected instead of silently ignored.
//
// Line endings are not content. A Windows checkout with core.autocrlf has the
// same files with CRLF, and without this every migration applied from Linux
// reads as edited there; the checksum of a file that has no CR is unchanged.
func (m Migration) Checksum() string {
	h := sha256.New()
	for _, s := range m.Statements {
		h.Write([]byte(strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n")))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Matches reports whether a recorded checksum is this migration's. Besides
// the current checksum it accepts the one computed before line endings were
// normalised, which is what an instance migrated from a CRLF checkout has on
// record: the same file, recorded the old way, is not an edit.
func (m Migration) Matches(recorded string) bool {
	if recorded == m.Checksum() {
		return true
	}
	h := sha256.New()
	for _, s := range m.Statements {
		h.Write([]byte(strings.TrimSpace(s)))
		h.Write([]byte{0})
	}
	return recorded == hex.EncodeToString(h.Sum(nil))
}

// Parse reads every `NNN_name.sql` file in fsys and returns them ordered by
// version. Files that are not .sql are ignored; malformed names are an error,
// because a migration that silently fails to load is worse than a failed boot.
func Parse(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}

	var migrations []Migration
	seen := make(map[int]string)

	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" {
			continue
		}

		version, name, err := parseFilename(e.Name())
		if err != nil {
			return nil, err
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("duplicate migration version %d: %s and %s", version, prev, e.Name())
		}
		seen[version] = e.Name()

		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", e.Name(), err)
		}

		statements := SplitStatements(string(body))
		if len(statements) == 0 {
			return nil, fmt.Errorf("migration %s contains no statements", e.Name())
		}

		migrations = append(migrations, Migration{
			Version:    version,
			Name:       name,
			Statements: statements,
		})
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})
	return migrations, nil
}

func parseFilename(filename string) (version int, name string, err error) {
	base := strings.TrimSuffix(filename, ".sql")
	underscore := strings.IndexByte(base, '_')
	if underscore <= 0 {
		return 0, "", fmt.Errorf("migration %q: expected NNN_name.sql", filename)
	}

	version, err = strconv.Atoi(base[:underscore])
	if err != nil {
		return 0, "", fmt.Errorf("migration %q: version prefix is not a number: %w", filename, err)
	}
	name = base[underscore+1:]
	if name == "" {
		return 0, "", fmt.Errorf("migration %q: missing name after version", filename)
	}
	return version, name, nil
}

// SplitStatements splits SQL on top-level semicolons.
//
// A naive strings.Split breaks on semicolons inside string literals, comments
// and dollar-quoted bodies, all three of which appear in these migrations. This
// walks the input instead, tracking which construct it is inside.
func SplitStatements(sql string) []string {
	var (
		statements []string
		current    strings.Builder
	)

	flush := func() {
		if s := strings.TrimSpace(current.String()); s != "" {
			statements = append(statements, s)
		}
		current.Reset()
	}

	for i := 0; i < len(sql); {
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			// Line comment: drop through end of line, keeping the newline so
			// tokens on either side do not fuse.
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				i = len(sql)
			} else {
				i += end
			}
			current.WriteByte(' ')

		case strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = len(sql) // unterminated: treat the rest as comment
			} else {
				i += 2 + end + 2
			}
			current.WriteByte(' ')

		case sql[i] == '\'':
			lit, next := scanQuoted(sql, i)
			current.WriteString(lit)
			i = next

		case sql[i] == '$':
			if lit, next, ok := scanDollarQuoted(sql, i); ok {
				current.WriteString(lit)
				i = next
				continue
			}
			current.WriteByte(sql[i])
			i++

		case sql[i] == ';':
			flush()
			i++

		default:
			current.WriteByte(sql[i])
			i++
		}
	}
	flush()

	return statements
}

// scanQuoted consumes a single-quoted literal starting at start, honouring both
// SQL doubled quotes (”) and backslash escapes. It returns the literal text and
// the index just past it.
func scanQuoted(sql string, start int) (string, int) {
	var b strings.Builder
	b.WriteByte('\'')

	for i := start + 1; i < len(sql); i++ {
		switch sql[i] {
		case '\\':
			b.WriteByte(sql[i])
			if i+1 < len(sql) {
				i++
				b.WriteByte(sql[i])
			}
		case '\'':
			b.WriteByte('\'')
			if i+1 < len(sql) && sql[i+1] == '\'' {
				i++
				b.WriteByte('\'')
				continue
			}
			return b.String(), i + 1
		default:
			b.WriteByte(sql[i])
		}
	}
	// Unterminated literal: hand back what we have rather than looping forever.
	return b.String(), len(sql)
}

// scanDollarQuoted consumes a $tag$ ... $tag$ body starting at start. ok is
// false when start is a bare '$' that does not open a dollar quote.
func scanDollarQuoted(sql string, start int) (lit string, next int, ok bool) {
	closeTag := strings.IndexByte(sql[start+1:], '$')
	if closeTag < 0 {
		return "", 0, false
	}
	tag := sql[start : start+1+closeTag+1] // includes both '$'
	for _, r := range tag[1 : len(tag)-1] {
		isTagChar := r == '_' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isTagChar {
			return "", 0, false
		}
	}

	bodyStart := start + len(tag)
	end := strings.Index(sql[bodyStart:], tag)
	if end < 0 {
		return sql[start:], len(sql), true // unterminated
	}
	stop := bodyStart + end + len(tag)
	return sql[start:stop], stop, true
}
