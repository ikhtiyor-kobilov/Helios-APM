package setup_test

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/setup"
)

func testParams() setup.Params {
	return setup.Params{
		Service:      "checkout",
		Environment:  "staging",
		Endpoint:     "https://helios.example.com:4318/",
		GRPCEndpoint: "helios.example.com:4317",
		APIKey:       "hlsk_0011aabb_secret",
	}
}

// The roadmap names these targets. A build that quietly drops one would ship a
// wizard whose list is shorter than the promise.
func TestTargetsCoverEveryPromisedRuntime(t *testing.T) {
	want := []string{
		"go", "node", "python", "java", "dotnet", "php", "ruby", "rust",
		"collector", "docker-compose", "kubernetes", "helm",
	}
	for _, id := range want {
		if _, ok := setup.Lookup(id); !ok {
			t.Errorf("target %q is missing", id)
		}
	}
	if got := len(setup.Targets()); got != len(want) {
		t.Errorf("Targets() returned %d entries, want %d", got, len(want))
	}
}

func TestTargetsListPlatformsFirst(t *testing.T) {
	targets := setup.Targets()
	if len(targets) == 0 {
		t.Fatal("no targets")
	}
	if targets[0].Kind != setup.KindPlatform {
		t.Errorf("first target is %s; the path that needs no code change should be shown first", targets[0].Kind)
	}
	seenLanguage := false
	for _, target := range targets {
		if target.Kind == setup.KindLanguage {
			seenLanguage = true
			continue
		}
		if seenLanguage {
			t.Errorf("%s is a platform listed after a language: the grouping is not contiguous", target.ID)
		}
	}
}

func TestRenderSubstitutesTheInstanceAndTheKey(t *testing.T) {
	p := testParams()
	for _, target := range setup.Targets() {
		t.Run(target.ID, func(t *testing.T) {
			out, err := setup.Render(target.ID, p)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if len(out.Snippets) == 0 {
				t.Fatal("no snippets")
			}

			var all strings.Builder
			for _, s := range out.Snippets {
				if s.Body == "" {
					t.Errorf("snippet %q is empty", s.Title)
				}
				if s.Language == "" {
					t.Errorf("snippet %q has no language, so the console cannot highlight it", s.Title)
				}
				all.WriteString(s.Body)
				all.WriteString("\n")
			}
			body := all.String()

			// A leftover action means a template that silently rendered nothing
			// where the endpoint or the key was supposed to go.
			if strings.Contains(body, "{{") {
				t.Errorf("%s left an unrendered template action:\n%s", target.ID, body)
			}
			if !strings.Contains(body, p.APIKey) {
				t.Errorf("%s does not carry the key it was rendered with", target.ID)
			}
			// The endpoint is trimmed of its trailing slash, so assert on that.
			if !strings.Contains(body, "https://helios.example.com:4318") {
				t.Errorf("%s does not carry this instance's endpoint", target.ID)
			}
			if !strings.Contains(body, p.Service) {
				t.Errorf("%s does not name the service", target.ID)
			}
			if len(out.Notes) == 0 {
				t.Errorf("%s has no notes: the things that go wrong for everyone are shared, so every target has some", target.ID)
			}
			// Without peer.service every database in the estate collapses into
			// one node named after its engine. It is the one piece of advice
			// that changes what the map is a map of, so no target may omit it.
			if !strings.Contains(strings.Join(out.Notes, "\n"), "peer.service") {
				t.Errorf("%s never mentions peer.service: its databases will all be drawn as one node", target.ID)
			}
		})
	}
}

func TestRenderRefusesAnUnknownTarget(t *testing.T) {
	if _, err := setup.Render("cobol", testParams()); err == nil {
		t.Error("Render accepted a target that does not exist")
	}
}

func TestDefaultsFillInAKeyPlaceholderThatCannotBeMistakenForAKey(t *testing.T) {
	out, err := setup.Render("go", setup.Params{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	body := out.Snippets[0].Body
	if !strings.Contains(body, "PASTE_YOUR_INGEST_KEY") {
		t.Errorf("a snippet rendered without a key should say so loudly:\n%s", body)
	}
	if strings.Contains(body, "hlsk_") {
		t.Error("the placeholder must not look like a real key")
	}
}

func TestRenderTrimsTheEndpointTrailingSlash(t *testing.T) {
	out, err := setup.Render("collector", setup.Params{Endpoint: "https://helios.example.com:4318/"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, s := range out.Snippets {
		// "4318//v1/traces" is the shape of the bug: two slashes where the
		// exporter appends its path.
		if strings.Contains(s.Body, "4318/") {
			t.Errorf("snippet %q keeps a trailing slash on the endpoint:\n%s", s.Title, s.Body)
		}
	}
}
