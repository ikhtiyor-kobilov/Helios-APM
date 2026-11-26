// Package analysis holds the arithmetic behind the latency heatmap and the
// attribute diff: the parts that are neither SQL nor HTTP, and that are worth
// testing without either.
package analysis

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	defaultTopValues = 20
	defaultDiffLimit = 50
	maxDiffLimit     = 200
)

// Count is one attribute value's frequency in one population.
type Count struct {
	Key   string
	Value string
	Count uint64
}

// Rank compares two populations and returns what explains the difference.
//
// The score is |p_sel − p_base| × p_sel rather than the lift everyone reaches
// for first. Lift alone ranks a value that appears three times in the
// selection and never in the baseline above one that covers four fifths of it:
// infinite ratio, no explanation. Multiplying by the selection share asks "how
// much of what I am looking at does this account for", which is the question.
//
// Values no more common in the selection than in the baseline are dropped.
// They are the background — the attributes every request carries — and
// including them buries the rows that mean something.
func Rank(selection, baseline []Count, selectionTotal, baselineTotal uint64, topValues, limit int) []model.AttributeDiff {
	if selectionTotal == 0 || len(selection) == 0 {
		return nil
	}
	if topValues <= 0 {
		topValues = defaultTopValues
	}
	switch {
	case limit <= 0:
		limit = defaultDiffLimit
	case limit > maxDiffLimit:
		limit = maxDiffLimit
	}

	type pair struct{ key, value string }
	base := make(map[pair]uint64, len(baseline))
	for _, c := range baseline {
		base[pair{c.Key, c.Value}] += c.Count
	}

	// A value the baseline never saw would divide by zero. The floor is one
	// hypothetical occurrence in the baseline, so "unseen" is reported as
	// "rarer than anything we measured" instead of as infinity — which is
	// both unencodable in JSON and a stronger claim than the data supports.
	baselineFloor := 0.0
	if baselineTotal > 0 {
		baselineFloor = 1 / float64(baselineTotal+1)
	}

	out := make([]model.AttributeDiff, 0, len(selection))
	for _, c := range selection {
		selShare := float64(c.Count) / float64(selectionTotal)

		baseCount := base[pair{c.Key, c.Value}]
		baseShare := 0.0
		if baselineTotal > 0 {
			baseShare = float64(baseCount) / float64(baselineTotal)
		}
		if selShare <= baseShare {
			continue
		}

		lift := 0.0
		switch {
		case baseShare > 0:
			lift = selShare / baseShare
		case baselineFloor > 0:
			lift = selShare / baselineFloor
		}

		row := model.AttributeDiff{
			Key:            c.Key,
			Value:          c.Value,
			SelectionCount: c.Count,
			SelectionShare: selShare,
			BaselineCount:  baseCount,
			BaselineShare:  baseShare,
			Lift:           lift,
			Score:          (selShare - baseShare) * selShare,
		}
		row.Summary = summarise(row)
		out = append(out, row)
	}

	// Ties are broken on the names so a refresh cannot reshuffle the table
	// under the reader: map iteration order upstream must not be visible.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Value < out[j].Value
	})

	// The per-key cap is applied after ranking, so a high-cardinality key
	// keeps its best values rather than its first ones.
	perKey := make(map[string]int, len(out))
	kept := out[:0]
	for _, row := range out {
		if perKey[row.Key] >= topValues {
			continue
		}
		perKey[row.Key]++
		kept = append(kept, row)
		if len(kept) == limit {
			break
		}
	}
	return kept
}

func summarise(d model.AttributeDiff) string {
	return fmt.Sprintf("%s=%s covers %s of the selection and %s of the baseline (%.1f× its baseline share)",
		d.Key, d.Value, percent(d.SelectionShare), percent(d.BaselineShare), d.Lift)
}

func percent(share float64) string {
	if share > 0 && share < 0.01 {
		return fmt.Sprintf("%.2f%%", share*100)
	}
	return fmt.Sprintf("%.0f%%", share*100)
}

// --- latency buckets --------------------------------------------------------

// bucketsPerDecade is the heatmap's vertical resolution. Latency is
// log-normal: linear bands spend every row on a tail nobody has and none on
// the hump everybody lives in. Two per decade puts roughly a band at 1 ms,
// 3 ms, 10 ms, 30 ms — the grain people already argue in.
const bucketsPerDecade = 2

// BucketOf is the Go half of the SQL bucket expression. The two must agree, or
// a cell would be labelled with a band it does not hold.
func BucketOf(durationNS int64) int {
	if durationNS < 1 {
		durationNS = 1
	}
	return int(math.Floor(math.Log10(float64(durationNS)) * bucketsPerDecade))
}

// BucketBounds returns the half-open nanosecond edges of a band.
func BucketBounds(index int) (low, high int64) {
	edge := func(i int) int64 {
		return int64(math.Ceil(math.Pow(10, float64(i)/bucketsPerDecade)))
	}
	return edge(index), edge(index + 1)
}

// --- heatmap columns --------------------------------------------------------

// heatmapSteps are the column widths a heatmap may use. A step outside this
// ladder produces columns that do not line up with anything else on the page,
// and the RED chart beside it snaps to the same kind of grain.
var heatmapSteps = []time.Duration{
	time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute,
	30 * time.Minute, time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// maxHeatmapColumns bounds the response and the drawing. A day at one-second
// resolution is 86,400 columns of a few pixels each: unreadable, and paid for
// in full by the database.
const maxHeatmapColumns = 120

// HeatmapStep picks the column width. A caller's own step is honoured as long
// as it lands on the ladder and does not blow the column budget; otherwise the
// range decides.
func HeatmapStep(r model.TimeRange, requested time.Duration) time.Duration {
	span := r.To.Sub(r.From)
	if span <= 0 {
		return heatmapSteps[0]
	}

	for _, step := range heatmapSteps {
		if step < requested {
			continue
		}
		if span/step <= maxHeatmapColumns {
			return step
		}
	}
	return heatmapSteps[len(heatmapSteps)-1]
}
