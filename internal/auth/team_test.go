package auth_test

import (
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Platform Team":    "platform-team",
		"  Payments  ":     "payments",
		"SRE / On-call":    "sre-on-call",
		"Team #1":          "team-1",
		"Ошибки":           "ошибки",
		"---":              "",
		"checkout_backend": "checkout-backend",
	}
	for in, want := range cases {
		if got := auth.Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServiceRefNormalizedFillsInTheEnvironment(t *testing.T) {
	got := auth.ServiceRef{Name: "  checkout  "}.Normalized()
	if got.Name != "checkout" {
		t.Errorf("name = %q, want it trimmed", got.Name)
	}
	if got.Environment != auth.DefaultEnvironment {
		t.Errorf("environment = %q, want the %q default the registry column uses",
			got.Environment, auth.DefaultEnvironment)
	}
}
