package model

import (
	"errors"
	"strings"
	"testing"
)

func TestSavedView_Validate(t *testing.T) {
	valid := SavedView{UserID: 1, Name: "payment errors", Route: "/logs", Query: "level=error&service=payments"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("a plain view was rejected: %v", err)
	}

	cases := map[string]SavedView{
		"no owner":          {Name: "x", Route: "/logs"},
		"no name":           {UserID: 1, Name: "  ", Route: "/logs"},
		"long name":         {UserID: 1, Name: strings.Repeat("x", 200), Route: "/logs"},
		"relative route":    {UserID: 1, Name: "x", Route: "logs"},
		"whitespace route":  {UserID: 1, Name: "x", Route: "/lo gs"},
		"oversized filters": {UserID: 1, Name: "x", Route: "/logs", Query: strings.Repeat("a", 5000)},
		// A protocol-relative route is the one that turns a saved view into an
		// open redirect, so it is refused explicitly rather than by accident.
		"off-site route": {UserID: 1, Name: "x", Route: "//evil.example"},
	}
	for name, view := range cases {
		if err := view.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error = %v, want ErrInvalid", name, err)
		}
	}
}
