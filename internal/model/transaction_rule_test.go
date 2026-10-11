package model

import (
	"errors"
	"testing"
)

func TestTransactionRule_LikePattern(t *testing.T) {
	for pattern, want := range map[string]string{
		"GET /api/health":  "GET /api/health",
		"* /internal/*":    "% /internal/%",
		"GET /100%_done":   `GET /100\%\_done`,
		`GET /a\b`:         `GET /a\\b`,
		"GET /orders/{id}": "GET /orders/{id}",
	} {
		if got := (TransactionRule{Pattern: pattern}).LikePattern(); got != want {
			t.Errorf("LikePattern(%q) = %q, want %q", pattern, got, want)
		}
	}
}

func TestTransactionRule_Validate(t *testing.T) {
	for _, pattern := range []string{"", "*", "***"} {
		if err := (TransactionRule{Pattern: pattern}).Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("pattern %q: err = %v, want ErrInvalid", pattern, err)
		}
	}
	long := make([]byte, maxTransactionPattern+1)
	for i := range long {
		long[i] = 'a'
	}
	if err := (TransactionRule{Pattern: string(long)}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("an over-long pattern was accepted")
	}
	if err := (TransactionRule{Pattern: "GET /api/health"}).Validate(); err != nil {
		t.Errorf("a plain pattern was refused: %v", err)
	}
}

func TestTransactionRule_Normalize(t *testing.T) {
	r := TransactionRule{Service: " webshop ", Pattern: "  GET /api/health\n", Note: " probe "}
	r.Normalize()
	if r.Service != "webshop" || r.Pattern != "GET /api/health" || r.Note != "probe" {
		t.Errorf("normalized = %+v", r)
	}
}
