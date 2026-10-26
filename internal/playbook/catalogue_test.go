package playbook

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The console shows a playbook in the reader's language by finding, under
// `pb.<ID>.`, the English catalogue entry whose text is the Go string, and
// then that key's Uzbek or Russian. So every string here must be in en.ts
// word for word, and each of those keys in the other two. On failure the
// English lines are printed ready to paste.

var conditionText = regexp.MustCompile(`(?s)c\.(?:require|check|measure)\(.*?"((?:[^"\\]|\\.)*)"\)`)

func playbookTexts(t *testing.T) map[string]string {
	src, err := os.ReadFile("rules.go")
	if err != nil {
		t.Fatal(err)
	}
	// Condition sentences live inside each rule's match func. The registry is
	// the one literal in rules.go, so its entries and the source's `id:` lines
	// are in the same order; each rule's block runs to the next one's.
	text := string(src)
	starts := regexp.MustCompile(`(?m)^\t\tid: `).FindAllStringIndex(text, -1)
	if len(starts) != len(registry) {
		t.Fatalf("rules.go has %d id lines and the registry %d rules", len(starts), len(registry))
	}
	out := map[string]string{}
	for i, r := range registry {
		start, end := starts[i][0], len(text)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		prefix := "pb." + r.id + "."
		out[prefix+"title"] = r.title
		out[prefix+"condition"] = r.condition
		for n, m := range conditionText.FindAllStringSubmatch(text[start:end], -1) {
			s, err := strconv.Unquote(`"` + m[1] + `"`)
			if err != nil {
				t.Fatal(err)
			}
			out[fmt.Sprintf("%sm%d", prefix, n+1)] = s
		}
		for _, steps := range []struct {
			tag   string
			steps []Step
		}{{"d", r.diagnostics}, {"r", r.remediation}} {
			for n, step := range steps.steps {
				out[fmt.Sprintf("%s%s%d", prefix, steps.tag, n+1)] = step.Action
				if step.Why != "" {
					out[fmt.Sprintf("%s%s%d.why", prefix, steps.tag, n+1)] = step.Why
				}
			}
		}
	}
	return out
}

func catalogue(t *testing.T, locale string) map[string]string {
	src, err := os.ReadFile("../../web/console/src/i18n/locales/" + locale + ".ts")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	entry := regexp.MustCompile(`(?m)^\s*'(pb\.[^']+)':\s*\n?\s*'((?:[^'\\]|\\.)*)'`)
	for _, m := range entry.FindAllStringSubmatch(string(src), -1) {
		out[m[1]] = strings.ReplaceAll(m[2], `\'`, `'`)
	}
	return out
}

func TestEveryPlaybookStringIsInTheCatalogues(t *testing.T) {
	texts := playbookTexts(t)
	if len(texts) < 100 {
		t.Fatalf("found only %d playbook strings; did rules.go change shape?", len(texts))
	}
	keys := make([]string, 0, len(texts))
	for k := range texts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	en := catalogue(t, "en")
	var wrong []string
	for _, k := range keys {
		if en[k] != texts[k] {
			wrong = append(wrong, fmt.Sprintf("  '%s': '%s',", k, strings.ReplaceAll(texts[k], "'", `\'`)))
		}
	}
	if len(wrong) > 0 {
		t.Errorf("en.ts is missing or differs on %d playbook strings:\n%s", len(wrong), strings.Join(wrong, "\n"))
	}
	for _, locale := range []string{"uz", "ru"} {
		have := catalogue(t, locale)
		var missing []string
		for _, k := range keys {
			if _, ok := have[k]; !ok {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			t.Errorf("%s.ts lacks %d playbook keys: %s", locale, len(missing), strings.Join(missing, " "))
		}
	}
}
