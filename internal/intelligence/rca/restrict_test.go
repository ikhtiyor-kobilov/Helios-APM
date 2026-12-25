package rca

import (
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

func ranked() model.RCAResult {
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	symptom := model.RCASymptom{Service: "checkout", Metric: model.MetricErrorRate}
	causes := []model.RCACause{
		{Kind: model.CauseService, Service: "ledger", Score: 0.9, Summary: "ledger moved first."},
		{Kind: model.CauseCall, Client: "checkout", Server: "postgres", Service: "postgres", Score: 0.6, Summary: "the call slowed."},
		{Kind: model.CauseCall, Client: "ledger", Server: "redis", Service: "redis", Score: 0.4},
	}
	shift := model.ChangePoint{Timestamp: at, Before: 0.01, After: 0.2}
	return model.RCAResult{
		Symptom: symptom, ChangePoint: &shift, Causes: causes,
		Narrative: narrate(symptom, shift, causes), NarrativePhrase: narratePhrase(symptom, shift, causes),
		Notes: make([]string, 0, 4), NotePhrases: make([]*model.Phrase, 0, 4),
	}
}

func TestRestrict_NamesOnlyWhatTheCallerMaySee(t *testing.T) {
	whole := ranked()
	got := Restrict(whole, []string{"checkout"})

	if len(got.Causes) != 1 || got.Causes[0].Server != "postgres" {
		t.Fatalf("causes = %+v, want the one call checkout itself makes", got.Causes)
	}
	if strings.Contains(got.Narrative, "ledger") || !strings.Contains(got.Narrative, "checkout -> postgres") {
		t.Errorf("narrative = %q, want it written for the candidate that is left", got.Narrative)
	}
	if got.NarrativePhrase.Args["cause"] != "checkout -> postgres" {
		t.Errorf("phrase = %+v", got.NarrativePhrase)
	}
	if len(got.Notes) != 1 || !strings.HasPrefix(got.Notes[0], "2 more candidates") || len(got.NotePhrases) != 1 {
		t.Errorf("notes = %q, want the count of what is withheld", got.Notes)
	}
	if len(whole.Causes) != 3 || !strings.Contains(whole.Narrative, "ledger") || len(whole.Notes) != 0 {
		t.Error("the original result was changed")
	}
}

func TestRestrict_NothingLeftSaysSo(t *testing.T) {
	got := Restrict(ranked(), []string{})
	if len(got.Causes) != 0 || strings.Contains(got.Narrative, "ledger") {
		t.Fatalf("got %+v", got)
	}
}

func TestRestrict_AnUnscopedCallerIsServedTheWholeAnswer(t *testing.T) {
	if got := Restrict(ranked(), nil); len(got.Causes) != 3 || len(got.Notes) != 0 {
		t.Fatalf("got %+v", got)
	}
}
