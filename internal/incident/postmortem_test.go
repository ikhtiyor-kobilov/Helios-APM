package incident_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

func snapshot(t *testing.T) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(model.RCAResult{
		Narrative: "checkout p99 rose 4x within a minute of payments slowing down",
		Causes: []model.RCACause{
			{Kind: model.CauseService, Service: "payments", Score: 0.82, Summary: "payments p99 moved first"},
			{Kind: model.CauseCall, Client: "checkout", Server: "payments", Score: 0.41, Summary: "the call got slower"},
		},
		Notes: []string{"no change events were logged near the window"},
	})
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return raw
}

func resolvedIncident(t *testing.T) incident.Incident {
	t.Helper()
	return incident.Incident{
		ID: 7, Title: "checkout is timing out", Status: incident.StatusResolved,
		Severity: incident.SeverityCritical, Service: "checkout", Environment: "production",
		Summary: "p99 above 800ms for five minutes", AssigneeName: "ikhtiyor",
		RCASnapshot: snapshot(t), Impact: "8% of checkouts failed",
		StartedAt: start, ResolvedAt: ptr(start.Add(42 * time.Minute)),
	}
}

func TestPostmortemLeadsWithTheFactsAnybodyAsksFirst(t *testing.T) {
	md := incident.Postmortem(resolvedIncident(t), nil, start.Add(time.Hour))

	for _, want := range []string{
		"# checkout is timing out",
		"**Status** | resolved",
		"**Severity** | critical",
		"**Service** | checkout (production)",
		"**Duration** | 42m",
		"**Owner** | ikhtiyor",
		"8% of checkouts failed",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("postmortem is missing %q:\n%s", want, md)
		}
	}
}

func TestPostmortemCarriesTheFrozenAnalysis(t *testing.T) {
	md := incident.Postmortem(resolvedIncident(t), nil, start.Add(time.Hour))

	if !strings.Contains(md, "checkout p99 rose 4x") {
		t.Fatalf("the narrative is missing:\n%s", md)
	}
	// The ranked candidates, with their scores, because a narrative without
	// the evidence under it is an assertion.
	if !strings.Contains(md, "payments") || !strings.Contains(md, "0.82") {
		t.Fatalf("the ranked causes are missing:\n%s", md)
	}
	if !strings.Contains(md, "checkout -> payments") {
		t.Fatalf("a call candidate is not named by both ends:\n%s", md)
	}
	if !strings.Contains(md, "no change events were logged") {
		t.Fatalf("the notes are missing:\n%s", md)
	}
}

func TestPostmortemSaysWhatIsNotWrittenYet(t *testing.T) {
	inc := resolvedIncident(t)
	inc.RootCause, inc.Lessons = "", ""
	md := incident.Postmortem(inc, nil, start.Add(time.Hour))

	// A blank heading reads as "there was no root cause", which is never true.
	if strings.Count(md, "_Not written yet._") != 2 {
		t.Fatalf("unwritten sections are not marked:\n%s", md)
	}
}

func TestPostmortemRendersTheTimelineInOrder(t *testing.T) {
	events := []incident.Event{
		{Kind: incident.EventComment, Actor: "ikhtiyor", Text: "rolled back", OccurredAt: start.Add(20 * time.Minute)},
		{Kind: incident.EventDetected, Actor: incident.ActorSystem, Text: "p99 above 800ms", OccurredAt: start},
	}
	md := incident.Postmortem(resolvedIncident(t), events, start.Add(time.Hour))

	detected := strings.Index(md, "p99 above 800ms\n")
	comment := strings.Index(md, "rolled back")
	if detected < 0 || comment < 0 {
		t.Fatalf("timeline rows are missing:\n%s", md)
	}
	if detected > comment {
		t.Fatalf("the timeline is not in chronological order:\n%s", md)
	}
	if !strings.Contains(md, "14:20:00 UTC") {
		t.Fatalf("timeline rows carry no time:\n%s", md)
	}
}

func TestPostmortemOfAnOngoingIncidentSaysSo(t *testing.T) {
	inc := resolvedIncident(t)
	inc.Status, inc.ResolvedAt = incident.StatusOpen, nil
	md := incident.Postmortem(inc, nil, start.Add(15*time.Minute))

	if !strings.Contains(md, "ongoing") {
		t.Fatalf("an unresolved incident is not marked ongoing:\n%s", md)
	}
	if !strings.Contains(md, "15m") {
		t.Fatalf("the duration so far is missing:\n%s", md)
	}
}

func TestPostmortemSurvivesAnUnreadableSnapshot(t *testing.T) {
	inc := resolvedIncident(t)
	// An older instance wrote a shape this build does not know. The evidence
	// is unreadable; the postmortem is not.
	inc.RCASnapshot = json.RawMessage(`{"nonsense":`)
	md := incident.Postmortem(inc, nil, start.Add(time.Hour))
	if !strings.Contains(md, "# checkout is timing out") {
		t.Fatalf("a bad snapshot lost the whole document:\n%s", md)
	}
}
