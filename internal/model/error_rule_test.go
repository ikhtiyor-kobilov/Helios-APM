package model_test

import (
	"errors"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestErrorRule_Validate(t *testing.T) {
	cases := []struct {
		name string
		rule model.ErrorRule
		ok   bool
	}{
		{"one status", model.ErrorRule{Kind: model.ErrorRuleHTTPStatus, Match: "404"}, true},
		{"a status class", model.ErrorRule{Kind: model.ErrorRuleHTTPStatus, Match: "4xx"}, true},
		{"an exception", model.ErrorRule{Kind: model.ErrorRuleException, Match: "*.NotFoundException"}, true},
		{"no kind", model.ErrorRule{Match: "404"}, false},
		{"no match", model.ErrorRule{Kind: model.ErrorRuleException}, false},
		{"not a status", model.ErrorRule{Kind: model.ErrorRuleHTTPStatus, Match: "abc"}, false},
		{"a status out of range", model.ErrorRule{Kind: model.ErrorRuleHTTPStatus, Match: "700"}, false},
		{"a 1xx class", model.ErrorRule{Kind: model.ErrorRuleHTTPStatus, Match: "1xx"}, false},
		{"every exception", model.ErrorRule{Kind: model.ErrorRuleException, Match: "**"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.rule.Normalize()
			err := c.rule.Validate()
			if c.ok && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !c.ok && !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("accepted, err = %v", err)
			}
		})
	}
}

func TestErrorRule_NormalizeLowersTheStatusClass(t *testing.T) {
	r := model.ErrorRule{Kind: " http_status ", Match: " 4XX "}
	r.Normalize()
	if r.Kind != model.ErrorRuleHTTPStatus || r.Match != "4xx" {
		t.Fatalf("normalized to %q %q", r.Kind, r.Match)
	}
}

func failedSpan(service string, http uint16, exceptions ...string) *model.Span {
	span := &model.Span{ServiceName: service, StatusCode: model.StatusError, HTTPStatusCode: http}
	for _, ex := range exceptions {
		span.Events = append(span.Events, model.Event{Name: "exception", Attributes: map[string]string{"exception.type": ex}})
	}
	return span
}

func TestErrorRules_Match(t *testing.T) {
	rules := model.CompileErrorRules([]model.ErrorRule{
		{ID: 1, Kind: model.ErrorRuleHTTPStatus, Match: "404"},
		{ID: 2, Service: "cart", Kind: model.ErrorRuleHTTPStatus, Match: "4xx"},
		{ID: 3, Kind: model.ErrorRuleException, Match: "*.ValidationError"},
	})

	cases := []struct {
		name string
		span *model.Span
		want int64
	}{
		{"a 404 anywhere", failedSpan("checkout", 404), 1},
		{"a 409 in checkout is still an error", failedSpan("checkout", 409), 0},
		{"a 409 in cart", failedSpan("cart", 409), 2},
		{"a named exception", failedSpan("checkout", 0, "app.forms.ValidationError"), 3},
		// One exception the rules know and one they do not is still a
		// failure: the second one is what went wrong.
		{"a named exception beside another", failedSpan("checkout", 0, "app.forms.ValidationError", "NullPointerException"), 0},
		{"another exception", failedSpan("checkout", 0, "NullPointerException"), 0},
		{"an error with nothing to match", failedSpan("checkout", 0), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := rules.Match(c.span); got != c.want {
				t.Fatalf("Match = %d, want %d", got, c.want)
			}
		})
	}

	ok := &model.Span{ServiceName: "checkout", HTTPStatusCode: 404}
	if got := rules.Match(ok); got != 0 {
		t.Fatalf("a span that did not fail matched rule %d", got)
	}
}

func TestErrorRules_Apply(t *testing.T) {
	rules := model.CompileErrorRules([]model.ErrorRule{{ID: 7, Kind: model.ErrorRuleHTTPStatus, Match: "404"}})
	spans := []model.Span{*failedSpan("checkout", 404), *failedSpan("checkout", 500)}

	if n := rules.Apply(spans); n != 1 {
		t.Fatalf("Apply = %d, want 1", n)
	}
	if spans[0].IsError() || spans[0].Attributes[model.ErrorRuleAttribute] != "7" {
		t.Fatalf("the 404 was not reclassified: status %v, attrs %v", spans[0].StatusCode, spans[0].Attributes)
	}
	if !spans[1].IsError() || spans[1].Attributes != nil {
		t.Fatalf("the 500 was touched: %+v", spans[1])
	}

	var none model.ErrorRules
	if n := none.Apply(spans); n != 0 {
		t.Fatalf("no rules applied %d", n)
	}
}
