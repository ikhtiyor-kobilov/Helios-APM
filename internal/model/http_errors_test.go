package model_test

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestParseHTTPErrorRange(t *testing.T) {
	for _, c := range []struct {
		in   string
		want model.HTTPErrorRange
		ok   bool
	}{
		{"", model.DefaultHTTPErrorRange, true},
		{"400-505", model.HTTPErrorRange{Lo: 400, Hi: 505}, true},
		{" 500 ", model.HTTPErrorRange{Lo: 500, Hi: 500}, true},
		{"off", model.HTTPErrorRange{}, true},
		{"200-299", model.HTTPErrorRange{}, false},
		{"505-400", model.HTTPErrorRange{}, false},
		{"4xx", model.HTTPErrorRange{}, false},
	} {
		got, err := model.ParseHTTPErrorRange(c.in)
		if (err == nil) != c.ok || (c.ok && got != c.want) {
			t.Errorf("ParseHTTPErrorRange(%q) = %v, %v; want %v ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
}

// A classic APM counts a transaction that answered 400 to 505 as an error. A
// client span, a status the application set OK, and a status out of range
// stay as the SDK left them.
func TestHTTPErrorRange_Apply(t *testing.T) {
	server := func(code uint16, status model.StatusCode) model.Span {
		return model.Span{Kind: model.KindServer, HTTPStatusCode: code, StatusCode: status}
	}
	spans := []model.Span{
		server(404, model.StatusUnset),
		server(401, model.StatusOK),
		server(302, model.StatusUnset),
		{Kind: model.KindClient, HTTPStatusCode: 404, StatusCode: model.StatusUnset},
		server(503, model.StatusError),
	}
	if changed := model.DefaultHTTPErrorRange.Apply(spans); changed != 1 {
		t.Fatalf("changed %d spans, want 1", changed)
	}
	if spans[0].StatusCode != model.StatusError || spans[0].Attributes[model.ErrorDetectedAttribute] != "http_status" {
		t.Errorf("404 = %+v, want an error marked as Helios's", spans[0])
	}
	for i, want := range []model.StatusCode{model.StatusOK, model.StatusUnset, model.StatusUnset, model.StatusError} {
		if spans[i+1].StatusCode != want || spans[i+1].Attributes[model.ErrorDetectedAttribute] != "" {
			t.Errorf("span %d = %+v, want status %v untouched", i+1, spans[i+1], want)
		}
	}
	if (model.HTTPErrorRange{}).Apply(spans) != 0 {
		t.Error("off changed a span")
	}
}

// A rule takes a status back out, as a disabled code in a classic APM: the
// 404 is counted, then the rule says it is not an error, and no mark is left.
func TestHTTPErrorRange_ARuleTakesAStatusBackOut(t *testing.T) {
	spans := []model.Span{{Kind: model.KindServer, HTTPStatusCode: 404}}
	model.DefaultHTTPErrorRange.Apply(spans)
	model.CompileErrorRules([]model.ErrorRule{{ID: 2, Kind: model.ErrorRuleHTTPStatus, Match: "404"}}).Apply(spans)
	if spans[0].StatusCode != model.StatusUnset || spans[0].Attributes[model.ErrorRuleAttribute] != "2" || spans[0].Attributes[model.ErrorDetectedAttribute] != "" {
		t.Errorf("span = %+v, want unset by rule 2 and no detection mark", spans[0])
	}
}
