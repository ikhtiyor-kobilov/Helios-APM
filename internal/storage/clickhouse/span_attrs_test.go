package clickhouse

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// A filter on an attribute ingest promoted reads its column: the attribute is
// no longer in span_attrs, so the map would match nothing.
func TestSpanAttributeFiltersReadPromotedColumns(t *testing.T) {
	p := &predicates{}
	p.addSpanAttribute("s.", "http.route", "/api/health/report")
	p.addSpanAttribute("s.", "http.response.status_code", "503")
	p.addSpanAttribute("s.", "tenant", "acme")
	want := []string{"s.http_route = ?", "toString(s.http_status_code) = ?", "(s.span_attrs[?] = ? OR s.resource_attrs[?] = ?)"}
	if strings.Join(p.clauses, " | ") != strings.Join(want, " | ") {
		t.Errorf("clauses = %q, want %q", p.clauses, want)
	}
	if len(p.args) != 6 || p.args[0] != "/api/health/report" || p.args[2] != "tenant" || p.args[4] != "tenant" {
		t.Errorf("args = %v", p.args)
	}
}

// Every key ingest promotes is mapped, so the two lists cannot drift apart:
// a key promoted and not mapped is one no search can find.
func TestEveryPromotedAttributeHasItsColumn(t *testing.T) {
	source, err := os.ReadFile("../../otlp/decode.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(source)
	start := strings.Index(body, "func promote(")
	if start < 0 {
		t.Fatal("no promote function in otlp/decode.go")
	}
	end := strings.Index(body[start:], "\n}\n")
	cases := regexp.MustCompile(`case ([^:]+):`).FindAllStringSubmatch(body[start:start+end], -1)
	keys := 0
	for _, match := range cases {
		for _, key := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(match[1], -1) {
			keys++
			if _, ok := promotedSpanColumns[key[1]]; !ok {
				t.Errorf("ingest promotes %q and no filter maps it to its column", key[1])
			}
		}
	}
	if keys < 20 {
		t.Fatalf("read %d promoted keys, the parse is wrong", keys)
	}
}
