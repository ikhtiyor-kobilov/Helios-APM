package profile

import (
	"testing"
	"time"
)

func TestParseFolded(t *testing.T) {
	samples, err := ParseFolded([]byte("main;handle;query 3\n\nmain;idle 0\nmain;render 2\n"),
		Meta{Service: "web", Type: "cpu", Received: time.Unix(10, 0)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 {
		t.Fatalf("samples = %d, want 2 (the zero line dropped)", len(samples))
	}
	if got := samples[0]; got.Value != 3 || len(got.Stack) != 3 || got.Stack[2] != "query" || got.ServiceName != "web" {
		t.Fatalf("first sample = %+v", got)
	}
	if _, err := ParseFolded([]byte("main;handle\n"), Meta{}, "", ""); err == nil {
		t.Fatal("a line without a count was accepted")
	}
}

func TestPyroscopeName(t *testing.T) {
	cases := []struct{ in, service, kind, env string }{
		{"checkout.cpu{env=prod,version=1.2}", "checkout", "cpu", "prod"},
		{"checkout.alloc_space", "checkout", "heap", ""},
		{"api.example.com", "api.example.com", "cpu", ""},
		{"onatili.wall{}", "onatili", "wall", ""},
	}
	for _, tc := range cases {
		service, kind, labels := PyroscopeName(tc.in)
		if service != tc.service || kind != tc.kind || labels["env"] != tc.env {
			t.Errorf("PyroscopeName(%q) = %q %q %v", tc.in, service, kind, labels)
		}
	}
}
