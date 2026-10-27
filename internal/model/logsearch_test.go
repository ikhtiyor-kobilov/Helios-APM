package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseLogSearch_ReadsEveryKindOfPart(t *testing.T) {
	got, err := ParseLogSearch(`service:checkout env:prod level:warn @http.status:500 "connection refused" timeout -healthcheck -"GET /ready" -@region:eu`)
	if err != nil {
		t.Fatalf("ParseLogSearch: %v", err)
	}
	if got.Service != "checkout" || got.Environment != "prod" || got.MinSeverity != SeverityWarn {
		t.Errorf("fields = %q %q %v", got.Service, got.Environment, got.MinSeverity)
	}
	if want := []string{"connection refused", "timeout"}; !reflect.DeepEqual(got.Terms, want) {
		t.Errorf("Terms = %q, want %q", got.Terms, want)
	}
	if want := []string{"healthcheck", "GET /ready"}; !reflect.DeepEqual(got.Excludes, want) {
		t.Errorf("Excludes = %q, want %q", got.Excludes, want)
	}
	if got.Attributes["http.status"] != "500" || got.ExcludeAttributes["region"] != "eu" {
		t.Errorf("attributes = %v, excluded = %v", got.Attributes, got.ExcludeAttributes)
	}
}

// Log lines are full of words with colons; a search for one is a search for
// that text, not a syntax error.
func TestParseLogSearch_AColonThatNamesNoFieldIsText(t *testing.T) {
	got, err := ParseLogSearch(`error:timeout user:42 "level:error in body"`)
	if err != nil {
		t.Fatalf("ParseLogSearch: %v", err)
	}
	if want := []string{"error:timeout", "user:42", "level:error in body"}; !reflect.DeepEqual(got.Terms, want) {
		t.Errorf("Terms = %q, want %q", got.Terms, want)
	}
	if got.MinSeverity != SeverityUnspecified {
		t.Errorf("a quoted level: became a filter: %v", got.MinSeverity)
	}
}

func TestParseLogSearch_QuotedAttributeValue(t *testing.T) {
	got, err := ParseLogSearch(`@user.name:"Ann Lee"`)
	if err != nil {
		t.Fatalf("ParseLogSearch: %v", err)
	}
	if got.Attributes["user.name"] != "Ann Lee" {
		t.Errorf("Attributes = %v", got.Attributes)
	}
}

func TestParseLogSearch_TraceAndSpan(t *testing.T) {
	got, err := ParseLogSearch("trace:4bf92f3577b34da6a3ce929d0e0e4736 span:00f067aa0ba902b7")
	if err != nil {
		t.Fatalf("ParseLogSearch: %v", err)
	}
	if got.TraceID.String() != "4bf92f3577b34da6a3ce929d0e0e4736" || got.SpanID.String() != "00f067aa0ba902b7" {
		t.Errorf("ids = %s %s", got.TraceID, got.SpanID)
	}
}

func TestParseLogSearch_EmptyIsEverything(t *testing.T) {
	for _, input := range []string{"", "   ", "-", `""`} {
		got, err := ParseLogSearch(input)
		if err != nil {
			t.Errorf("%q: %v", input, err)
			continue
		}
		if !reflect.DeepEqual(got, LogSearch{}) {
			t.Errorf("%q = %+v, want nothing", input, got)
		}
	}
}

// Each mistake is named, so the box can say what to fix.
func TestParseLogSearch_RejectsWhatItCannotMean(t *testing.T) {
	cases := map[string]string{
		`"unclosed`:                 "never closed",
		"level:loud":                "level:loud",
		"trace:xyz":                 "trace:xyz",
		"service:a service:b":       "given twice",
		"level:warn level:error":    "given twice",
		"-service:checkout":         "only text and @attributes",
		"@status":                   "@key:value",
		"@:500":                     "@key:value",
		strings.Repeat("word ", 25): "at most 24 parts",
	}
	for input, want := range cases {
		_, err := ParseLogSearch(input)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want one mentioning %q", input, err, want)
		}
	}
}

func FuzzParseLogSearch(f *testing.F) {
	for _, seed := range []string{`service:a "b c" -d @e:f`, `-"`, `"`, `@:`, `a:b:c`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		got, err := ParseLogSearch(input)
		if err != nil {
			return
		}
		for _, term := range append(got.Terms, got.Excludes...) {
			if term == "" {
				t.Fatalf("%q produced an empty term", input)
			}
		}
	})
}
