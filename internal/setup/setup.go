// Package setup renders the instructions that connect a service to HELIOS.
//
// The instructions are generated rather than written into the documentation
// because the three things that matter in them — this instance's endpoint, the
// service's name, and a key that exists — are different for every reader. A
// documentation page can only show placeholders, and a placeholder is the step
// where onboarding stops.
package setup

import (
	"fmt"
	"sort"
	"strings"
	"text/template"
)

// Kind separates the paths that need a code change from the ones that do not.
// The console groups by it, because "I can do this without touching the app"
// is the first question an operator asks.
type Kind string

const (
	// KindLanguage is an SDK or agent inside the process.
	KindLanguage Kind = "language"
	// KindPlatform is a collector, a sidecar or a cluster-wide agent.
	KindPlatform Kind = "platform"
)

// Params is what gets substituted into a target's instructions.
type Params struct {
	Service      string
	Environment  string
	Endpoint     string
	GRPCEndpoint string
	APIKey       string
}

// Snippet is one block a reader copies.
type Snippet struct {
	Title string `json:"title"`
	// Filename is set when the block is a file rather than a command, so the
	// console can show where it belongs.
	Filename string `json:"filename,omitempty"`
	// Language names the syntax for highlighting: bash, go, yaml, and so on.
	Language string `json:"language"`
	Body     string `json:"body"`
}

// Target is one way to connect.
type Target struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  Kind   `json:"kind"`
	// Summary is one sentence: what this path does and what it costs.
	Summary string `json:"summary"`
	DocsURL string `json:"docs_url,omitempty"`
	// AutoInstrumented says whether the application code is left alone. It is
	// the fact that decides which target a newcomer should pick, so it is a
	// field rather than something to infer from the snippets.
	AutoInstrumented bool `json:"auto_instrumented"`

	snippets []snippetTemplate
	notes    []string
}

type snippetTemplate struct {
	title    string
	filename string
	language string
	body     string
}

// Instructions is a rendered target.
type Instructions struct {
	Target   Target    `json:"target"`
	Snippets []Snippet `json:"snippets"`
	// Notes are the things that are true regardless of the language: which
	// header carries the key, what the endpoint must be reachable from.
	Notes []string `json:"notes"`
}

// Targets lists everything that can be connected, platforms first: the reader
// who can avoid a code change should see that option before the one that needs
// one.
func Targets() []Target {
	out := make([]Target, 0, len(catalogue))
	for _, t := range catalogue {
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == KindPlatform
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// Lookup returns one target by id.
func Lookup(id string) (Target, bool) {
	t, ok := catalogue[strings.ToLower(strings.TrimSpace(id))]
	return t, ok
}

// Defaults fills in what the caller left empty, so a snippet is never rendered
// with a blank service name or an endpoint that says nothing.
func (p Params) Defaults() Params {
	if p.Service = strings.TrimSpace(p.Service); p.Service == "" {
		p.Service = "my-service"
	}
	if p.Environment = strings.TrimSpace(p.Environment); p.Environment == "" {
		p.Environment = "production"
	}
	if p.Endpoint = strings.TrimRight(strings.TrimSpace(p.Endpoint), "/"); p.Endpoint == "" {
		p.Endpoint = "http://localhost:4318"
	}
	if p.GRPCEndpoint = strings.TrimSpace(p.GRPCEndpoint); p.GRPCEndpoint == "" {
		p.GRPCEndpoint = "localhost:4317"
	}
	if p.APIKey = strings.TrimSpace(p.APIKey); p.APIKey == "" {
		// A placeholder that cannot be mistaken for a key, so a snippet copied
		// before a key was minted fails loudly rather than reporting nothing.
		p.APIKey = "PASTE_YOUR_INGEST_KEY"
	}
	return p
}

// Render produces the instructions for one target.
func Render(id string, p Params) (Instructions, error) {
	target, ok := Lookup(id)
	if !ok {
		return Instructions{}, fmt.Errorf("setup: no such target %q", id)
	}
	p = p.Defaults()

	out := Instructions{Target: target, Snippets: make([]Snippet, 0, len(target.snippets))}
	for _, s := range target.snippets {
		body, err := renderTemplate(target.ID+"/"+s.title, s.body, p)
		if err != nil {
			return Instructions{}, err
		}
		out.Snippets = append(out.Snippets, Snippet{
			Title: s.title, Filename: s.filename, Language: s.language, Body: body,
		})
	}

	out.Notes = append(out.Notes, sharedNotes...)
	out.Notes = append(out.Notes, target.notes...)
	return out, nil
}

func renderTemplate(name, body string, p Params) (string, error) {
	tmpl, err := template.New(name).Parse(body)
	if err != nil {
		return "", fmt.Errorf("setup: parse %s: %w", name, err)
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, p); err != nil {
		return "", fmt.Errorf("setup: render %s: %w", name, err)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// sharedNotes are appended to every target. They are the four things that go
// wrong for everyone: the endpoint is not reachable from where the service
// runs, the key is not on the request, the service name is not what the reader
// expected to see in the console, or the databases on the map are named after
// the software rather than after what they hold.
var sharedNotes = []string{
	"The endpoint must be reachable from wherever the service runs — inside Docker that is the container network address, not localhost.",
	"The key travels in the Authorization header as a bearer token; X-Helios-Api-Key works too for agents that cannot set arbitrary headers.",
	"The service appears under the name in OTEL_SERVICE_NAME. Change it there and it becomes a second service in the console, not a rename.",
	// A node nobody instruments is named by what its callers say about it, and
	// what they say by default is db.system. Every PostgreSQL on the map then
	// collapses into one circle called `postgresql` — one node, one set of
	// numbers, for databases that have nothing to do with each other. Setting
	// peer.service is the difference between a map of the estate and a map of
	// the technologies it uses.
	// The mapping variable is the Java agent's; the Node SDK ignores it
	// (checked 2026-10-17 against auto-instrumentations-node 0.81.2), which
	// is why the note names the hook route too.
	"Set peer.service on calls that leave the process — OTEL_INSTRUMENTATION_COMMON_PEER_SERVICE_MAPPING on the Java agent, an instrumentation hook in Node, or the attribute itself. Without it a database is drawn as `postgresql`; with it, as `orders-db`.",
	// The console opens on an application, and a service without one sits in
	// "unassigned" with no map of its own.
	"Set service.namespace to the application the service belongs to (OTEL_RESOURCE_ATTRIBUTES=service.namespace=shop,...). The console is organised by application; without it the service is listed as unassigned.",
}
