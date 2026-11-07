// Package logs turns raw log bodies into the shapes they repeat in.
//
// A production service emits millions of lines and a few dozen distinct
// messages; everything between them is a request id, a duration or a host name.
// Replacing those variable parts with placeholders gives a template, and
// counting templates is what turns a log stream into something a person can
// read at a glance.
//
// The template is computed once, at ingest, and stored beside the line. Doing
// it at query time would mean reading every body of every window — the exact
// cost the feature exists to avoid.
package logs

import (
	"regexp"
	"strings"
)

const (
	// maxBodyBytes bounds the work one line can cause. A stack trace or a
	// serialised payload can be megabytes, and its first line already carries
	// the shape; the rest only slows the hot path down.
	maxBodyBytes = 4096
	// maxTemplateBytes bounds what is stored. Templates are grouped and
	// displayed, and a template nobody can read on screen is not a pattern.
	maxTemplateBytes = 512
	// ellipsis marks a template that was cut short, so a reader can tell a
	// truncated shape from a short one.
	ellipsis = "…"
)

// The replacements run in order, and the order is the design: a UUID is also a
// run of hex digits, and a hex digest is also a run of digits, so the most
// specific pattern must claim its text first.
//
// Each one also names what its text cannot do without, checked with a plain
// scan before the regexp runs. Most lines have no email, no URL and often no
// digit, and ten regexp passes per line were 7% of the collector's CPU under
// load; a skipped pass is one that could not have matched, so the template is
// the same either way.
var replacements = []struct {
	pattern *regexp.Regexp
	with    string
	needs   func(string) bool
	// min, when set, leaves a match shorter than this many bytes untouched.
	min int
}{
	// 2026-09-04T10:00:00.123456Z, 2026-09-04 10:00:00, 10:00:00.123
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`), "<ts>", hasDigit, 0},
	{regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`), "<date>", hasDigit, 0},
	{regexp.MustCompile(`\b\d{2}:\d{2}:\d{2}(\.\d+)?\b`), "<time>", hasDigit, 0},
	// Not hasDigit: a UUID can be all letters. It cannot be without dashes.
	{regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`), "<uuid>", has("-"), 0},
	{regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`), "<email>", has("@"), 0},
	{regexp.MustCompile(`\b[a-z][a-z0-9+.-]*://[^\s"']+`), "<url>", has("://"), 0},
	{regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b`), "<ip>", hasDigit, 0},
	{regexp.MustCompile(`\b0[xX][0-9a-fA-F]+\b`), "<hex>", hasDigit, 0},
	// A trace id, a span id, a git sha or a digest: long enough that it cannot
	// be a word, and containing at least one digit so that "deadbeefdeadbeef"
	// style English does not get swallowed.
	{regexp.MustCompile(`\b(?:[0-9a-f]*\d[0-9a-f]*){16,}\b`), "<hex>", hasDigit, 0},
	// A shorter id: a truncated uuid, a request ref. Letters and digits side by
	// side in a hex alphabet are not a word, and without this the digits alone
	// are replaced below, so every `ref=c365384de5` is a pattern of its own.
	{regexp.MustCompile(`\b[0-9a-fA-F]*(?:\d[a-fA-F]|[a-fA-F]\d)[0-9a-fA-F]*\b`), "<hex>", hasDigit, 8},
	// A number, but only where it stands on its own: the leading group keeps
	// the "1" in "v1", "utf8" and "h2" out of the template, because those are
	// part of the message rather than part of the data.
	{regexp.MustCompile(`(^|[^A-Za-z0-9_])[+-]?\d+(\.\d+)?`), "${1}<num>", hasDigit, 0},
}

var whitespace = regexp.MustCompile(`\s+`)

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

func has(sub string) func(string) bool {
	return func(s string) bool { return strings.Contains(s, sub) }
}

// needsCollapse reports whether the whitespace pass would change anything
// beyond what TrimSpace does: a run of two spaces, or any \s other than a
// space (RE2's \s is [\t\n\f\r ]).
func needsCollapse(s string) bool {
	return strings.Contains(s, "  ") || strings.ContainsAny(s, "\t\n\f\r")
}

// Pattern returns the template a body belongs to.
//
// The result is deterministic and depends on nothing but the body, which is
// what lets two collectors, or a collector and a backfill, agree on the same
// grouping without coordinating.
func Pattern(body string) string {
	if body == "" {
		return ""
	}

	template := body
	if len(template) > maxBodyBytes {
		template = truncate(template, maxBodyBytes)
	}

	// Only the first line: a stack trace's frames are the same shape every time
	// the same error happens, and keeping them would make every trace with a
	// different line number its own pattern.
	if idx := strings.IndexByte(template, '\n'); idx >= 0 {
		template = template[:idx]
	}

	for _, r := range replacements {
		if !r.needs(template) {
			continue
		}
		if r.min == 0 {
			template = r.pattern.ReplaceAllString(template, r.with)
			continue
		}
		template = r.pattern.ReplaceAllStringFunc(template, func(match string) string {
			if len(match) < r.min {
				return match
			}
			return r.with
		})
	}

	if needsCollapse(template) {
		template = whitespace.ReplaceAllString(template, " ")
	}
	template = strings.TrimSpace(template)
	if len(template) > maxTemplateBytes {
		template = truncate(template, maxTemplateBytes) + ellipsis
	}
	return template
}

// truncate cuts at a rune boundary. Cutting mid-rune would produce invalid
// UTF-8, which ClickHouse stores happily and every consumer then renders as a
// replacement character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !isRuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
