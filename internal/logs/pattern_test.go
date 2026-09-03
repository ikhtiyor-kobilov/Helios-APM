package logs

import (
	"strings"
	"testing"
)

func TestPatternReplacesVariableParts(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "ids and durations",
			body: `request 4f2a1c3d-1111-2222-3333-444455556666 completed in 132.5ms`,
			want: `request <uuid> completed in <num>ms`,
		},
		{
			name: "trace id",
			body: `span 9f8e7d6c5b4a39281726354453627180 exported`,
			want: `span <hex> exported`,
		},
		{
			name: "timestamp prefix",
			body: `2026-09-04T10:00:00.123Z INFO checkout started`,
			want: `<ts> INFO checkout started`,
		},
		{
			name: "peer address",
			body: `connection from 10.0.3.17:54233 refused`,
			want: `connection from <ip> refused`,
		},
		{
			name: "url and status",
			body: `GET https://api.example.com/v1/orders/8812 returned 503`,
			want: `GET <url> returned <num>`,
		},
		{
			name: "version tokens survive",
			body: `starting helios v2 on h2 with utf8 encoding`,
			want: `starting helios v2 on h2 with utf8 encoding`,
		},
		{
			name: "hex literal",
			body: `mask 0xFF00 applied to 12 items`,
			want: `mask <hex> applied to <num> items`,
		},
		{
			name: "email",
			body: `login failed for ikhtiyor@example.com after 3 attempts`,
			want: `login failed for <email> after <num> attempts`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Pattern(c.body); got != c.want {
				t.Errorf("Pattern(%q)\n got %q\nwant %q", c.body, got, c.want)
			}
		})
	}
}

// Two lines that differ only in their data must land on one template; that is
// the whole point of the feature.
func TestPatternGroupsSiblingLines(t *testing.T) {
	a := Pattern(`checkout 8812 took 41ms for user 991`)
	b := Pattern(`checkout 9930 took 7ms for user 4`)
	if a != b {
		t.Errorf("sibling lines produced different templates:\n%q\n%q", a, b)
	}

	other := Pattern(`payment 8812 declined`)
	if other == a {
		t.Error("unrelated messages collapsed into one template")
	}
}

func TestPatternKeepsOnlyTheFirstLine(t *testing.T) {
	body := "panic: runtime error\n\tgoroutine 1 [running]\n\tmain.go:42"
	if got := Pattern(body); got != "panic: runtime error" {
		t.Errorf("Pattern() = %q, want the first line only", got)
	}
}

func TestPatternTruncatesLongBodies(t *testing.T) {
	body := strings.Repeat("word ", 4000)
	got := Pattern(body)
	if len(got) > maxTemplateBytes+len(ellipsis) {
		t.Errorf("template is %d bytes, over the cap", len(got))
	}
	if !strings.HasSuffix(got, ellipsis) {
		t.Error("a truncated template must say so")
	}
}

func TestPatternHandlesEmptyAndUnicode(t *testing.T) {
	if Pattern("") != "" {
		t.Error("an empty body must give an empty template")
	}
	// A multi-byte body at the truncation boundary must stay valid UTF-8.
	got := Pattern(strings.Repeat("ё", maxTemplateBytes))
	if !strings.HasSuffix(got, ellipsis) {
		t.Error("expected truncation")
	}
	for _, r := range got {
		if r == '�' {
			t.Fatal("truncation split a rune")
		}
	}
}
