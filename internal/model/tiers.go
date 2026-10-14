package model

// TierNodes is how many of a service's instances — its nodes, in the words of
// a flow map — are in each state over a window.
//
// It is what the ring around a tier on the map is drawn from: a tier whose
// error rate is 2% can be one pod failing every call or every pod failing a
// few, and those are different incidents. The rollup says how much is wrong;
// the ring says where.
type TierNodes struct {
	Total    int `json:"total"`
	OK       int `json:"ok"`
	Warn     int `json:"warn"`
	Error    int `json:"error"`
	Critical int `json:"critical"`
	// Idle instances reported in the window but answered nothing in it.
	Idle int `json:"idle"`
}

// TierNodesFilter selects the window and scope the counts are taken over.
type TierNodesFilter struct {
	Range       TimeRange
	Environment string
	// AllowedServices restricts the services counted. Nil is unrestricted;
	// see ServiceFilter for why empty is not.
	AllowedServices []string
}

// Node health boundaries on the error rate, the same ones the console grades a
// service with (web/console/src/lib/health.ts), so a ring and the colour of
// the tier inside it can never disagree about what "failing" means.
const (
	nodeWarnRate     = 0.01
	nodeErrorRate    = 0.05
	nodeCriticalRate = 0.2
)

// Count files one instance's window under its state.
func (t *TierNodes) Count(calls, errors uint64) {
	t.Total++
	if calls == 0 {
		t.Idle++
		return
	}
	rate := float64(errors) / float64(calls)
	switch {
	case rate >= nodeCriticalRate:
		t.Critical++
	case rate >= nodeErrorRate:
		t.Error++
	case rate >= nodeWarnRate:
		t.Warn++
	default:
		t.OK++
	}
}
