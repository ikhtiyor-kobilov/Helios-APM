package rca

import (
	"fmt"
	"slices"

	"github.com/sirius-io/sirius/internal/model"
)

// Restrict is an analysis as a caller who may see only these services is shown
// it. Candidates outside them are removed, and the sentence is written again
// for what is left: it names the leading candidate, which may be one of those.
//
// A call candidate is judged by its caller. Its far end is a dependency that
// reports no spans of its own, a database say, and belongs to no team.
//
// nil allows everything, as it does everywhere a scope is passed.
func Restrict(result model.RCAResult, allowed []string) model.RCAResult {
	if allowed == nil {
		return result
	}
	kept := make([]model.RCACause, 0, len(result.Causes))
	for _, cause := range result.Causes {
		owner := cause.Service
		if cause.Kind == model.CauseCall {
			owner = cause.Client
		}
		if slices.Contains(allowed, owner) {
			kept = append(kept, cause)
		}
	}
	hidden := len(result.Causes) - len(kept)
	if hidden == 0 {
		return result
	}

	result.Causes = kept
	if result.ChangePoint != nil {
		result.Narrative = narrate(result.Symptom, *result.ChangePoint, kept)
		result.NarrativePhrase = narratePhrase(result.Symptom, *result.ChangePoint, kept)
	} else {
		result.Narrative, result.NarrativePhrase = "", nil
	}
	// Copied first: the caller's slices may be a cached or stored result.
	result.Notes, result.NotePhrases = slices.Clone(result.Notes), slices.Clone(result.NotePhrases)
	result.Notes = append(result.Notes, fmt.Sprintf(
		"%d more candidates are in services outside your access.", hidden))
	result.NotePhrases = append(result.NotePhrases, model.Say("say.rca.note.outOfScope", "count", hidden))
	return result
}
