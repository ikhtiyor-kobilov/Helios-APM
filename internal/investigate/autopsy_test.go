package investigate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func investigationForAutopsy(t *testing.T) Investigation {
	t.Helper()
	store := cascadeStore()
	store.issues = []model.Issue{{
		Fingerprint: "abc123", Service: "payment", Exception: "TimeoutError",
		OccurrenceCount: 412, Endpoint: "/charge",
	}}
	store.changes = []model.ChangeEvent{{
		ID: 7, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.8.1",
		Environment: "production", OccurredAt: at(0),
	}}

	engine := newEngine(t, store)
	result, err := engine.Investigate(context.Background(), Request{Range: window(), IncidentID: 1021})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	return result
}

func TestAutopsyHasEverySection(t *testing.T) {
	resolved := origin.Add(18 * time.Minute)
	report := GenerateAutopsy(AutopsyInput{
		Investigation:   investigationForAutopsy(t),
		Title:           "INC-1021 checkout failing",
		Status:          "resolved",
		StartedAt:       origin,
		DetectedAt:      origin.Add(2 * time.Minute),
		ResolvedAt:      &resolved,
		KnownCoverage:   true,
		AlertedServices: []string{"payment"},
	})

	if report.WhatHappened == "" || report.RootCause == "" || report.FirstBadEvent == "" {
		t.Fatalf("the first three sections are not all filled: %#v", report)
	}
	if len(report.Timeline) == 0 {
		t.Error("no chronology")
	}
	if report.BlastRadius.Summary == "" {
		t.Error("no blast radius")
	}
	if report.RecoverySeconds != 18*60 || report.DetectionSeconds != 2*60 {
		t.Errorf("recovery %v, detection %v", report.RecoverySeconds, report.DetectionSeconds)
	}
	if len(report.Prevention) == 0 || len(report.MissingResilience) == 0 {
		t.Error("the two sections that change anything are empty")
	}

	// The missing-coverage sections are the point of the whole document.
	joined := strings.Join(report.MissingAlerts, " | ")
	if !strings.Contains(joined, "postgres") {
		t.Errorf("postgres is in the causal chain and has no alert; nothing said so: %s", joined)
	}
}

// A postmortem is pasted into a wiki, and nobody pastes JSON.
func TestAutopsyRendersMarkdown(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{
		Investigation: investigationForAutopsy(t),
		Title:         "INC-1021 checkout failing",
		StartedAt:     origin,
	})

	for _, heading := range []string{
		"# Incident autopsy",
		"## 1. What happened",
		"## 2. Root cause",
		"## 3. First bad event",
		"## 4. Timeline",
		"## 7. Blast radius",
		"## 12. Recommended prevention",
		"## 14. Missing resilience",
	} {
		if !strings.Contains(report.Markdown, heading) {
			t.Errorf("the rendered report has no %q section", heading)
		}
	}
}

// A person's account of the impact beats a count of endpoints, and their root
// cause beats the engine's.
func TestAutopsyPrefersWhatAHumanWrote(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{
		Investigation: investigationForAutopsy(t),
		Impact:        "Checkout was unavailable for eighteen minutes for about 40% of customers.",
		RootCause:     "A connection leak introduced in payment v2.8.1.",
		Lessons:       "The pool alert fires at saturation, which is too late.",
		StartedAt:     origin,
	})

	if !strings.HasPrefix(report.WhatHappened, "Checkout was unavailable") {
		t.Errorf("what happened = %q, want the operator's own account", report.WhatHappened)
	}
	if !strings.HasPrefix(report.RootCause, "A connection leak") {
		t.Errorf("root cause = %q, want the operator's own", report.RootCause)
	}
	if !strings.Contains(report.Markdown, "too late") {
		t.Error("the lessons were not carried into the document")
	}
}

// Forty timeouts on one service are one fact, not forty lines.
func TestAutopsyChronologyIsOnePerThing(t *testing.T) {
	inv := investigationForAutopsy(t)
	for i := 0; i < 40; i++ {
		inv.Timeline = append(inv.Timeline,
			event(at(20+i), model.EventTimeout, "payment", "", "t9"))
	}

	report := GenerateAutopsy(AutopsyInput{Investigation: inv, StartedAt: origin})
	var timeouts int
	for _, entry := range report.Timeline {
		if entry.Kind == string(model.EventTimeout) && entry.Source == "payment" {
			timeouts++
		}
	}
	if timeouts > 1 {
		t.Fatalf("%d timeout lines for one service", timeouts)
	}
	for i := 1; i < len(report.Timeline); i++ {
		if report.Timeline[i].At.Before(report.Timeline[i-1].At) {
			t.Fatal("the chronology is out of order")
		}
	}
}

// "We did not look" and "there is nothing" are different answers, and the
// report has to give the honest one.
func TestAutopsyWithoutCoverageInformation(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{
		Investigation: investigationForAutopsy(t),
		StartedAt:     origin,
	})
	joined := strings.Join(report.MissingAlerts, " ")
	if !strings.Contains(joined, "not checked") {
		t.Fatalf("missing coverage was asserted without checking it: %s", joined)
	}
}

// The console says the report in the reader's language: every sentence the
// engine wrote has its phrase beside it, list for list.
func TestAutopsyCarriesItsSentencesForTheConsole(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{
		Investigation:   investigationForAutopsy(t),
		StartedAt:       origin,
		KnownCoverage:   true,
		AlertedServices: []string{"payment"},
	})

	if len(report.WhatHappenedPhrases) == 0 || report.RootCausePhrase == nil {
		t.Fatalf("what happened %v, root cause %v: want phrases", report.WhatHappenedPhrases, report.RootCausePhrase)
	}
	if report.FirstBadEventPhrase == nil || report.FirstBadEventPhrase.Key != "say.autopsy.firstBad" {
		t.Errorf("first bad = %+v, want say.autopsy.firstBad", report.FirstBadEventPhrase)
	}
	for name, pair := range map[string]struct {
		text    []string
		phrases []*model.Phrase
	}{
		"missing alerts":     {report.MissingAlerts, report.MissingAlertsPhrases},
		"missing resilience": {report.MissingResilience, report.MissingResiliencePhrases},
	} {
		if len(pair.phrases) != len(pair.text) {
			t.Errorf("%s: %d phrases for %d sentences", name, len(pair.phrases), len(pair.text))
			continue
		}
		for i, phrase := range pair.phrases {
			if phrase == nil {
				t.Errorf("%s[%d] %q has no phrase", name, i, pair.text[i])
			}
		}
	}
	if len(report.PreventionPhrases) != len(report.Prevention) || report.PreventionPlaybook == "" {
		t.Errorf("prevention: %d phrases for %d steps, playbook %q", len(report.PreventionPhrases),
			len(report.Prevention), report.PreventionPlaybook)
	}
}

// What a person wrote is shown as they wrote it, in whatever language that was.
func TestAutopsyLeavesAHumansWordsUntranslated(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{
		Investigation: investigationForAutopsy(t),
		Impact:        "Checkout was down.",
		RootCause:     "A connection leak.",
	})
	if report.WhatHappenedPhrases != nil || report.RootCausePhrase != nil {
		t.Errorf("phrases %v / %v, want none for a human's own account", report.WhatHappenedPhrases, report.RootCausePhrase)
	}
}

// Production incident 78 (2026-11-27): the ranking found its leader too weak
// to name, and the autopsy wrote that leader's summary down as the root cause.
func TestAutopsyNamesNoRootCauseTheEvidenceDoesNotSupport(t *testing.T) {
	inv := investigationForAutopsy(t)
	inv.RootCause.Component, inv.RootCause.Score = "webshop", 30.8
	inv.RootCause.Summary = "webshop: 31/100. The strongest evidence: it is one of the affected services."
	inv.Certainty = certainty([]model.RootCauseCandidate{*inv.RootCause})

	report := GenerateAutopsy(AutopsyInput{Investigation: inv, Title: "Latency above baseline"})
	if strings.Contains(report.RootCause, "strongest evidence") {
		t.Errorf("root cause = %q, want no candidate written down as the cause", report.RootCause)
	}
	if report.RootCause != "No root cause was established: the strongest candidate, webshop, scores only 31 of 100." ||
		report.RootCausePhrase == nil || report.RootCausePhrase.Key != "say.autopsy.unproven" ||
		report.RootCausePhrase.Args["component"] != "webshop" {
		t.Errorf("root cause = %q %+v, want the sentence that says none was established and why", report.RootCause, report.RootCausePhrase)
	}
}

func TestAutopsyOfAnEmptyInvestigation(t *testing.T) {
	report := GenerateAutopsy(AutopsyInput{Investigation: Investigation{}, Title: "nothing happened"})
	if report.RootCause == "" || report.FirstBadEvent == "" {
		t.Fatal("an empty investigation must still produce sentences that say so")
	}
	if report.RootCausePhrase == nil || report.RootCausePhrase.Key != "say.autopsy.noRootCause" ||
		report.FirstBadEventPhrase == nil || report.FirstBadEventPhrase.Key != "say.autopsy.noFirstBad" {
		t.Errorf("phrases %+v / %+v, want the sentences that say nothing was found",
			report.RootCausePhrase, report.FirstBadEventPhrase)
	}
	if !strings.Contains(report.Markdown, "# Incident autopsy") {
		t.Fatal("no document was rendered")
	}
}
