package investigate

import (
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// Certainty levels.
const (
	CertaintyConclusive   = "conclusive"
	CertaintyAmbiguous    = "ambiguous"
	CertaintyInsufficient = "insufficient"
)

// Certainty is the ranking's own account of how much it can be trusted.
type Certainty struct {
	Level  string `json:"level"`
	Reason string `json:"reason"`
}

// The thresholds are on the 0..100 evidence score, and they are judgments,
// not fitted values: across the recorded failure scenarios a single clear
// cause scores 67–83 and leads the next candidate by more than five points,
// while two unrelated simultaneous failures both score under 50. A score is
// never a probability, and neither is this.
const (
	// strongScore is the least a leading candidate needs to be named alone.
	strongScore = 55.0
	// weakScore is below which nothing is named at all.
	weakScore = 35.0
	// clearLead is how far ahead of the second the first must be.
	clearLead = 5.0
)

// certainty reads the ranked candidates. Insufficient when there is nothing
// or only something weak; ambiguous when the leader is not strong or not
// clearly ahead; conclusive otherwise.
func certainty(candidates []model.RootCauseCandidate) Certainty {
	if len(candidates) == 0 {
		return Certainty{CertaintyInsufficient, "no component has evidence against it in this window"}
	}
	top := candidates[0]
	if top.Score < weakScore {
		return Certainty{CertaintyInsufficient, fmt.Sprintf("the strongest candidate, %s, scores only %.0f", top.Component, top.Score)}
	}
	if len(candidates) > 1 && top.Score-candidates[1].Score <= clearLead {
		return Certainty{CertaintyAmbiguous, fmt.Sprintf("%s (%.0f) and %s (%.0f) are within %.0f points of each other",
			top.Component, top.Score, candidates[1].Component, candidates[1].Score, clearLead)}
	}
	if top.Score < strongScore {
		if len(candidates) > 1 {
			return Certainty{CertaintyAmbiguous, fmt.Sprintf("%s leads at %.0f, short of a clear answer; %s (%.0f) may be a second, separate cause",
				top.Component, top.Score, candidates[1].Component, candidates[1].Score)}
		}
		return Certainty{CertaintyAmbiguous, fmt.Sprintf("%s is the only candidate and scores %.0f, short of a clear answer", top.Component, top.Score)}
	}
	return Certainty{CertaintyConclusive, fmt.Sprintf("%s scores %.0f and leads the next candidate by more than %.0f points", top.Component, top.Score, clearLead)}
}
