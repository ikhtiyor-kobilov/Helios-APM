package causal

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
)

// "Why is this red?"
//
// Every node on a service map, every incident and every red number gets the
// same button, and it is answered from templates over facts that were already
// computed. There is no generation here: each sentence is a format string with
// measurements substituted into it, so the same situation always produces the
// same words, and a sentence that says something wrong is a bug with a line
// number rather than a sampling artefact.
//
// The ordering is the design. An operator reads the first two lines and stops,
// so the first two lines are what changed and by how much — not what the
// system thinks about it.

// ExplainInput is the facts an explanation is assembled from. All of them are
// optional; an explanation made of two sentences is better than one that
// waits for data that is not coming.
type ExplainInput struct {
	Subject string
	// DNA supplies "what changed and from what", which is the strongest
	// opening sentence there is.
	DNA *model.ServiceDNA
	// Anomalies supply the moments.
	Anomalies []model.Anomaly
	// Candidate is the leading root-cause candidate, if the incident has been
	// scored.
	Candidate *model.RootCauseCandidate
	// Chain is the causal chain's component labels, in order.
	Chain []string
	// Cause is the failure further down that this subject's errors report. When
	// it is known it is the first thing said: everything else here describes a
	// symptom.
	Cause *model.ErrorCause
	// TopIssue is the error that dominates, and Share is the fraction of
	// failing traces that carry it.
	TopIssue *model.Issue
	Share    float64
	Blast    *model.BlastRadius
	// FirstBad is the first bad event's own sentence.
	FirstBad       string
	FirstBadPhrase *model.Phrase
	// Hotspots are the subject's nodes and requests that stand out.
	Hotspots []model.Hotspot
}

// maxReasons is how many sentences an explanation carries. Beyond five nobody
// reads them, and the sixth is always the weakest.
const maxReasons = 5

// Explain renders the deterministic answer.
func Explain(in ExplainInput) model.Explanation {
	subject := in.Subject
	if subject == "" && in.Candidate != nil {
		subject = in.Candidate.Component
	}

	reasons := make([]string, 0, maxReasons)
	phrases := make([]model.Phrase, 0, maxReasons)
	say := func(english string, phrase *model.Phrase) {
		reasons = append(reasons, english)
		phrases = append(phrases, *phrase)
	}

	if in.Cause != nil {
		what := in.Cause.Type
		if text := in.Cause.Text(); text != "" {
			what = strings.TrimSpace(what + ": " + text)
		}
		// A network code said in words, when the cause was one: the reader
		// gets what happened rather than ECONNREFUSED. The sentence is whole,
		// so it follows the share rather than ending a clause.
		if in.Cause.Plain != nil {
			plain := i18n.Say(i18n.EN, in.Cause.Plain, what)
			say(fmt.Sprintf("%.0f%% of these errors come from %s. %s", in.Cause.Share*100, in.Cause.Service, plain),
				model.Say("say.reason.causedBy.plain", "share_ratio", in.Cause.Share, "service", in.Cause.Service, "what", in.Cause.Plain))
		} else {
			say(fmt.Sprintf("%.0f%% of these errors come from %s: %s.", in.Cause.Share*100, in.Cause.Service, what),
				model.Say("say.reason.causedBy", "share_ratio", in.Cause.Share, "service", in.Cause.Service, "what", what))
		}
	}

	// 1 and 2: what measurably changed, worst first. This is what the question
	// is actually asking.
	if in.DNA != nil {
		said := map[[2]float64]bool{}
		for _, m := range changedMeasures(in.DNA) {
			// When every dependency is a database, "dependency latency" and
			// "database latency" are one number under two names.
			if key := [2]float64{m.Baseline, m.Current}; said[key] {
				continue
			} else {
				said[key] = true
			}
			say(fmt.Sprintf("%s changed from %s to %s%s.",
				m.Name, formatMeasure(m.Baseline, m.Unit), formatMeasure(m.Current, m.Unit), ratioSuffix(m)),
				measurePhrase(m))
			if len(reasons) >= 2 {
				break
			}
		}
	}

	// 3: the dominant error, with the share that makes it dominant.
	if in.TopIssue != nil {
		if in.Share > 0 {
			say(fmt.Sprintf("%.0f%% of the failing traces carry %s.", in.Share*100, Describe(*in.TopIssue)),
				model.Say("say.reason.issueShare", "share_ratio", in.Share, "issue", DescribePhrase(*in.TopIssue)))
		} else {
			say(Describe(*in.TopIssue)+".", DescribePhrase(*in.TopIssue))
		}
	}

	// 4: what moved first, which is the sentence that turns a symptom into a
	// direction to walk in.
	if in.FirstBad != "" {
		phrase := in.FirstBadPhrase
		if phrase == nil {
			phrase = model.Say("say.reason.raw", "text", in.FirstBad)
		}
		say(capitalise(in.FirstBad)+".", phrase)
	} else if first, ok := earliestAnomaly(in.Anomalies); ok {
		say(fmt.Sprintf("The earliest confirmed anomaly was %s at %s.",
			first.Subject, first.Timestamp.UTC().Format("15:04:05")),
			model.Say("say.reason.earliestAnomaly", "subject", first.Subject, "at", first.Timestamp))
	}

	// 5: how it spread.
	switch {
	case len(in.Chain) >= 2:
		say(fmt.Sprintf("The failure propagated %s.", strings.Join(in.Chain, " → ")),
			model.Say("say.reason.chain", "chain", strings.Join(in.Chain, " → ")))
	case in.Blast != nil && in.Blast.ServiceCount > 1:
		phrase := in.Blast.SummaryPhrase
		if phrase == nil {
			phrase = model.Say("say.reason.raw", "text", in.Blast.Summary)
		}
		say(capitalise(in.Blast.Summary)+".", model.Say("say.reason.spread", "blast", phrase))
	}

	if len(reasons) > maxReasons {
		reasons, phrases = reasons[:maxReasons], phrases[:maxReasons]
	}
	if len(reasons) == 0 {
		say("Nothing measurable changed in this window: no anomaly was confirmed and no error dominates.",
			model.Say("say.reason.nothing"))
	}

	explanation := model.Explanation{
		Subject:       subject,
		Reasons:       reasons,
		ReasonPhrases: phrases,
		Candidate:     in.Candidate,
		Issue:         in.TopIssue,
		Hotspots:      in.Hotspots,
	}
	if in.Candidate != nil {
		explanation.Evidence = in.Candidate.Evidence
		explanation.Summary = fmt.Sprintf("%s: the leading candidate is %s at %.0f out of 100",
			subject, in.Candidate.Component, in.Candidate.Score)
		explanation.SummaryPhrase = model.Say("say.explanation.summary", "subject", subject,
			"component", in.Candidate.Component, "score", math.Round(in.Candidate.Score))
	} else {
		explanation.Summary = reasons[0]
		explanation.SummaryPhrase = &phrases[0]
	}
	return explanation
}

// changedMeasures are the DNA measures outside their band, largest relative
// departure first.
func changedMeasures(dna *model.ServiceDNA) []model.DNAMeasure {
	out := make([]model.DNAMeasure, 0, len(dna.Measures))
	for _, m := range dna.Measures {
		if m.Changed {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return departure(out[i]) > departure(out[j])
	})
	return out
}

func departure(m model.DNAMeasure) float64 {
	if m.Baseline == 0 {
		return 0
	}
	d := m.Current/m.Baseline - 1
	if d < 0 {
		return -d
	}
	return d
}

// formatMeasure writes a value in its unit where the unit is one a person
// reads differently: 350000000 nanoseconds is 350ms.
func formatMeasure(v float64, unit string) string {
	if unit == "ns" && v >= 0 {
		return formatNS(uint64(v))
	}
	return formatValue(v)
}

func ratioSuffix(m model.DNAMeasure) string {
	if m.Baseline == 0 || m.Current == 0 {
		return ""
	}
	return fmt.Sprintf(" (%.1f×)", m.Current/m.Baseline)
}

// measurePhrase is "p95 latency changed from 80ms to 1.2s (15×)" for the
// console, with each value carried in the unit its formatter expects.
func measurePhrase(m model.DNAMeasure) *model.Phrase {
	name := model.Term("say.measure." + strings.ReplaceAll(m.Name, " ", "_"))
	from, to := m.Baseline, m.Current
	suffix := ""
	switch m.Unit {
	case "ns":
		suffix = "_ns"
	case "seconds":
		from, to, suffix = from*1e9, to*1e9, "_ns"
	case "ratio":
		suffix = "_ratio"
	case "per_second":
		suffix = "_rate"
	}
	key := "say.reason.changed"
	ratio := 0.0
	if m.Baseline != 0 && m.Current != 0 {
		key, ratio = "say.reason.changedBy", math.Round(m.Current/m.Baseline*10)/10
	}
	return model.Say(key, "measure", name, "from"+suffix, from, "to"+suffix, to, "ratio_x", ratio)
}

func earliestAnomaly(anomalies []model.Anomaly) (model.Anomaly, bool) {
	var best model.Anomaly
	var found bool
	for _, a := range anomalies {
		if !a.Severity.AtLeast(model.SeverityHigh) {
			continue
		}
		if !found || a.Timestamp.Before(best.Timestamp) {
			best, found = a, true
		}
	}
	return best, found
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
