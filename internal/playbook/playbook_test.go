package playbook

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func matched(books []Playbook, id string) (Playbook, bool) {
	for _, b := range books {
		if b.ID == id {
			return b, true
		}
	}
	return Playbook{}, false
}

func TestRegistryCoversTheSpecsList(t *testing.T) {
	want := []string{
		DBPoolExhaustion, DependencyTimeout, CacheLatency, QueueLag, HTTP5xxSpike,
		ConnectionRefused, HighP99Latency, MemoryPressure, CPUSaturation,
		DiskPressure, RetryStorm, SlowQuery,
	}
	have := map[string]bool{}
	for _, id := range IDs() {
		have[id] = true
	}
	for _, id := range want {
		if !have[id] {
			t.Errorf("no playbook for %s", id)
		}
	}
}

// The pattern the spec opens with: pool above 95%, requests waiting, and the
// database itself is not slow.
func TestPoolExhaustionMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 1.0, WaitingConnections: 27,
		EventCounts:  map[model.EventType]int{model.EventPoolExhaustion: 3},
		LatencyRatio: 1.1,
	}, Target{Platform: PlatformDocker})

	book, ok := matched(books, DBPoolExhaustion)
	if !ok {
		t.Fatalf("pool exhaustion did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f with every condition met", book.Confidence)
	}
	if len(book.Diagnostics) < 5 {
		t.Fatalf("%d diagnostic steps, want the five the spec lists", len(book.Diagnostics))
	}
	if book.Diagnostics[0].Order != 1 {
		t.Fatal("steps are not numbered")
	}
	if books[0].ID != DBPoolExhaustion {
		t.Fatalf("best match is %s", books[0].ID)
	}
}

// The discriminator that matters: a pool full because every query is slow is a
// slow-query problem, and the fix is in the other playbook.
func TestPoolExhaustionYieldsToSlowQueries(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 0.6, WaitingConnections: 0,
		LatencyRatio: 6, SlowQueries: 12,
		EventCounts: map[model.EventType]int{model.EventDBSlowQuery: 12},
	}, Target{})

	if _, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatal("pool exhaustion matched with an unsaturated pool")
	}
	if book, ok := matched(books, SlowQuery); !ok || book.Confidence < 0.9 {
		t.Fatalf("slow query did not match cleanly: %#v", books)
	}
}

func TestDependencyTimeoutMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", ConnectionType: "http",
		LatencyRatio: 8, P99NS: 2_900_000_000, TimeoutNS: 2_000_000_000,
		EventCounts: map[model.EventType]int{model.EventTimeout: 40},
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})

	book, ok := matched(books, DependencyTimeout)
	if !ok {
		t.Fatalf("dependency timeout did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f", book.Confidence)
	}
	var mentionsTimeoutConfig bool
	for _, step := range book.Diagnostics {
		if strings.Contains(strings.ToLower(step.Action), "timeout configuration") {
			mentionsTimeoutConfig = true
		}
	}
	if !mentionsTimeoutConfig {
		t.Fatal("the timeout playbook does not mention the timeout configuration")
	}
}

// Refused connections fail immediately: the latency does not rise at all,
// which is what separates them from a timeout.
func TestConnectionRefusedMatchesOnFlatLatency(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", LatencyRatio: 1.0,
		EventCounts: map[model.EventType]int{model.EventDependencyFailure: 30},
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})

	if _, ok := matched(books, ConnectionRefused); !ok {
		t.Fatalf("connection refused did not match: %#v", books)
	}
	if _, ok := matched(books, DependencyTimeout); ok {
		t.Fatal("a timeout playbook matched a failure with no latency increase")
	}
}

func TestRetryStormMatches(t *testing.T) {
	books := Match(Signals{
		Service: "gateway", Dependency: "order",
		RetryRatio: 2.4, ErrorRate: 0.2, BaselineErrorRate: 0.004,
		EventCounts: map[model.EventType]int{model.EventTimeout: 100},
	}, Target{})
	if book, ok := matched(books, RetryStorm); !ok || book.Confidence != 1 {
		t.Fatalf("retry storm did not match: %#v", books)
	}
}

// A pattern that barely matched is a guess, and a wrong playbook costs more
// time than no playbook.
func TestMatchDropsWeakMatches(t *testing.T) {
	books := Match(Signals{Service: "order", PoolUtilisation: 0.96}, Target{})
	if book, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatalf("a single matched condition produced a playbook at %.2f", book.Confidence)
	}
}

func TestMatchOfNothing(t *testing.T) {
	if books := Match(Signals{}, Target{}); len(books) != 0 {
		t.Fatalf("empty signals produced %#v", books)
	}
}

// The guarantee, not the convention: a destructive command never leaves this
// package, whatever a caller asks for.
func TestNoDestructiveCommandIsEverEmitted(t *testing.T) {
	inputs := []Signals{
		{PoolUtilisation: 1, WaitingConnections: 5, EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1}, LatencyRatio: 1},
		{ConnectionType: "cache", LatencyRatio: 4, CacheHitRatio: 0.4, EventCounts: map[model.EventType]int{model.EventCacheFailure: 2}},
		{ConnectionType: "messaging", QueueLagSeconds: 300, EventCounts: map[model.EventType]int{model.EventQueueLag: 4}},
	}
	for _, platform := range []string{PlatformDocker, PlatformKubernetes, ""} {
		for _, signals := range inputs {
			for _, book := range Match(signals, Target{Platform: platform}) {
				for _, command := range book.Commands {
					if command.Safety == SafetyDestructive {
						t.Fatalf("%s offered a destructive command: %q", book.ID, command.Command)
					}
					if command.Safety == "" {
						t.Fatalf("%s offered an ungraded command: %q", book.ID, command.Command)
					}
				}
			}
		}
	}
}

// The destructive commands exist in the source so the list of what must never
// be offered is reviewable; safeOnly is what keeps them in.
func TestSafeOnlyDropsThemAtTheBoundary(t *testing.T) {
	raw := dbPoolCommands(Signals{Service: "order"}, Target{})
	var found bool
	for _, c := range raw {
		if c.Safety == SafetyDestructive {
			found = true
		}
	}
	if !found {
		t.Skip("the pool playbook no longer lists a destructive command")
	}
	for _, c := range safeOnly(raw) {
		if c.Safety == SafetyDestructive {
			t.Fatal("safeOnly let one through")
		}
	}
}

func TestCommandsFollowThePlatform(t *testing.T) {
	k8s := Match(Signals{
		Service: "order", CPU: 0.94, LatencyRatio: 2,
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})
	book, ok := matched(k8s, CPUSaturation)
	if !ok {
		t.Fatalf("cpu saturation did not match: %#v", k8s)
	}
	var sawKubectl bool
	for _, c := range book.Commands {
		if strings.HasPrefix(c.Command, "kubectl") {
			sawKubectl = true
		}
		if strings.HasPrefix(c.Command, "docker") {
			t.Fatalf("a docker command was offered to a Kubernetes deployment: %q", c.Command)
		}
		if !strings.Contains(c.Command, "prod") && strings.HasPrefix(c.Command, "kubectl") && strings.Contains(c.Command, "-n ") {
			t.Fatalf("the namespace was not substituted: %q", c.Command)
		}
	}
	if !sawKubectl {
		t.Fatal("no kubectl command was generated for a Kubernetes deployment")
	}

	compose := Match(Signals{Service: "order", CPU: 0.94, LatencyRatio: 2}, Target{Platform: PlatformDocker, Project: "helios"})
	book, _ = matched(compose, CPUSaturation)
	var sawCompose bool
	for _, c := range book.Commands {
		if strings.Contains(c.Command, "docker") {
			sawCompose = true
		}
	}
	if !sawCompose {
		t.Fatal("no docker command was generated for a compose deployment")
	}
}

func TestEveryCommandExplainsItself(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 1, WaitingConnections: 12, LatencyRatio: 1,
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1},
	}, Target{Platform: PlatformDocker})
	for _, book := range books {
		for _, c := range book.Commands {
			if c.Label == "" || c.Explanation == "" {
				t.Fatalf("%s offered an unexplained command: %#v", book.ID, c)
			}
		}
	}
}

func TestDescribe(t *testing.T) {
	books := Match(Signals{
		PoolUtilisation: 1, WaitingConnections: 3, LatencyRatio: 1,
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1},
	}, Target{})
	if got := Describe(books[0]); !strings.Contains(got, "%") {
		t.Fatalf("Describe() = %q, want the matched fraction in it", got)
	}
}
