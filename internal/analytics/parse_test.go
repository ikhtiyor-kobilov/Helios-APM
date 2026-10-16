package analytics

import (
	"errors"
	"strings"
	"testing"
)

func TestParse_ASelectWithEveryClause(t *testing.T) {
	q, err := Parse(`SELECT transaction, count(*), p95(duration) FROM transactions
		WHERE service = 'checkout' AND (duration > 500 OR status = 'error') AND NOT http_status IN (404, 409)
		GROUP BY transaction ORDER BY p95(duration) DESC LIMIT 20`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(q.Select) != 3 || q.Select[0].Field != "transaction" || q.Select[1].Agg != "count" || !q.Select[1].Star || q.Select[2].Agg != "p95" {
		t.Errorf("select = %+v", q.Select)
	}
	if len(q.GroupBy) != 1 || q.GroupBy[0].Field != "transaction" {
		t.Errorf("group by = %+v", q.GroupBy)
	}
	if q.OrderBy == nil || q.OrderBy.Item.Agg != "p95" || !q.OrderBy.Desc {
		t.Errorf("order by = %+v", q.OrderBy)
	}
	if q.Limit != 20 {
		t.Errorf("limit = %d", q.Limit)
	}
	and, ok := q.Where.(*Logical)
	if !ok || and.Op != "AND" || len(and.Terms) != 3 {
		t.Fatalf("where = %#v", q.Where)
	}
	if or, ok := and.Terms[1].(*Logical); !ok || or.Op != "OR" {
		t.Errorf("the parenthesised OR was not kept as one term: %#v", and.Terms[1])
	}
	if not, ok := and.Terms[2].(*Not); !ok {
		t.Errorf("NOT was lost: %#v", and.Terms[2])
	} else if in, ok := not.Term.(*In); !ok || len(in.Values) != 2 || in.Values[0].Number != 404 {
		t.Errorf("IN list = %#v", not.Term)
	}
}

func TestParse_TheShortestQueries(t *testing.T) {
	for _, text := range []string{
		"SELECT *",
		"select * from transactions",
		"SELECT count(*)",
		"SELECT service, uniq(user) GROUP BY service",
		"SELECT * WHERE attributes['cart.items'] = '3'",
		"SELECT * WHERE transaction LIKE 'GET /orders*'",
		"SELECT avg(duration) WHERE env != 'staging';",
	} {
		if _, err := Parse(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}

// Every refusal says where, so the console can point at it.
func TestParse_RefusesWithAPosition(t *testing.T) {
	for text, want := range map[string]string{
		"":                                         "SELECT",
		"DELETE FROM transactions":                 "SELECT",
		"SELECT nope":                              "unknown field",
		"SELECT * FROM spans":                      "transactions",
		"SELECT median(duration)":                  "unknown function",
		"SELECT * WHERE service = ":                "a value",
		"SELECT * WHERE service = 'x":              "unterminated",
		"SELECT * LIMIT 0":                         "LIMIT",
		"SELECT * LIMIT 100000":                    "LIMIT",
		"SELECT * WHERE duration > 'slow'":         "number",
		"SELECT * WHERE service > 3":               "text",
		"SELECT service, count(*)":                 "GROUP BY",
		"SELECT * GROUP BY service":                "GROUP BY",
		"SELECT * ORDER BY p95(duration)":          "ORDER BY",
		"SELECT count(service)":                    "count",
		"SELECT * WHERE service = 'a' extra":       "unexpected",
		"SELECT * WHERE transaction LIKE 3":        "text",
		"SELECT * WHERE attributes[3] = 'x'":       "attribute",
		"SELECT * WHERE ((((((((((((((((((service": "deep",
	} {
		_, err := Parse(text)
		var perr *Error
		if !errors.As(err, &perr) {
			t.Errorf("%q: err = %v, want a parse error", text, err)
			continue
		}
		if !strings.Contains(perr.Message, want) {
			t.Errorf("%q: message %q does not mention %q", text, perr.Message, want)
		}
		if perr.Pos < 0 || perr.Pos > len(text) {
			t.Errorf("%q: position %d outside the text", text, perr.Pos)
		}
	}
}
