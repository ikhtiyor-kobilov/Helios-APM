package investigate

import (
	"context"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

// A store the whole pipeline can be driven through without a database.
//
// The point of the causal/investigate split is that every judgement is made in
// causal, over values. This fake is what proves the plumbing feeds those
// values in the right order — and it is what makes the ten failure scenarios
// runnable in a unit test instead of against a live ClickHouse.

type fakeStore struct {
	topology  model.Topology
	events    []model.SignalEvent
	issues    []model.Issue
	coverage  model.TraceCoverage
	counts    model.SignalCounts
	resources map[string]model.ResourceSnapshot
	series    map[string]model.REDSeries
	services  []model.ServiceSummary
	details   map[string]model.ServiceDetail
	changes   []model.ChangeEvent

	// failures make one query fail, to prove the pipeline degrades into a note
	// rather than an error.
	failIssues    bool
	failCoverage  bool
	failResources bool

	// calls records what was asked, so a test can assert the pipeline does not
	// read a series per service in a hundred-service estate.
	redCalls int
}

func (f *fakeStore) Topology(context.Context, model.TopologyFilter) (model.Topology, error) {
	return f.topology, nil
}

func (f *fakeStore) RED(_ context.Context, filter model.REDFilter) (model.REDSeries, error) {
	f.redCalls++
	if series, ok := f.series[filter.Service]; ok {
		return series, nil
	}
	return model.REDSeries{Service: filter.Service, Range: filter.Range, StepSeconds: 60}, nil
}

func (f *fakeStore) EdgeRED(_ context.Context, filter model.EdgeREDFilter) (model.REDSeries, error) {
	return model.REDSeries{Range: filter.Range, StepSeconds: 60}, nil
}

func (f *fakeStore) Services(context.Context, model.ServiceFilter) ([]model.ServiceSummary, error) {
	return f.services, nil
}

func (f *fakeStore) Service(_ context.Context, name string, _ model.ServiceFilter) (model.ServiceDetail, error) {
	if detail, ok := f.details[name]; ok {
		return detail, nil
	}
	return model.ServiceDetail{ServiceSummary: model.ServiceSummary{Name: name}}, nil
}

func (f *fakeStore) FailureEvents(context.Context, model.SignalFilter) ([]model.SignalEvent, error) {
	return f.events, nil
}

func (f *fakeStore) Issues(context.Context, model.IssueFilter) ([]model.Issue, error) {
	if f.failIssues {
		return nil, errUnavailable
	}
	return f.issues, nil
}

func (f *fakeStore) FailingTraceCoverage(context.Context, model.SignalFilter) (model.TraceCoverage, error) {
	if f.failCoverage {
		return model.TraceCoverage{}, errUnavailable
	}
	return f.coverage, nil
}

func (f *fakeStore) SignalCounts(context.Context, model.SignalFilter) (model.SignalCounts, error) {
	return f.counts, nil
}

func (f *fakeStore) Resources(context.Context, model.SignalFilter) (map[string]model.ResourceSnapshot, error) {
	if f.failResources {
		return nil, errUnavailable
	}
	return f.resources, nil
}

func (f *fakeStore) Changes(context.Context, model.ChangeFilter) ([]model.ChangeEvent, error) {
	return f.changes, nil
}

type stringError string

func (e stringError) Error() string { return string(e) }

const errUnavailable = stringError("the store is unavailable")

// fakeHistory serves past incidents for the similarity step.
type fakeHistory struct{ features []causal.IncidentFeatures }

func (h *fakeHistory) IncidentFeatures(context.Context, int) ([]causal.IncidentFeatures, error) {
	return h.features, nil
}

// fakeRegistry supplies criticality tiers.
type fakeRegistry struct{ entries []model.ServiceRegistryEntry }

func (r *fakeRegistry) Registry(context.Context, string) ([]model.ServiceRegistryEntry, error) {
	return r.entries, nil
}

// fakeInvestigationStore is the worker's persistence.
type fakeInvestigationStore struct {
	saved   []Investigation
	links   [][]Link
	latest  map[int64]Investigation
	nextID  int64
	saveErr error
}

func newFakeInvestigationStore() *fakeInvestigationStore {
	return &fakeInvestigationStore{latest: map[int64]Investigation{}}
}

func (s *fakeInvestigationStore) SaveInvestigation(_ context.Context, inv Investigation, links []Link) (Investigation, error) {
	if s.saveErr != nil {
		return Investigation{}, s.saveErr
	}
	s.nextID++
	inv.ID = s.nextID
	s.saved = append(s.saved, inv)
	s.links = append(s.links, links)
	s.latest[inv.IncidentID] = inv
	return inv, nil
}

func (s *fakeInvestigationStore) LatestInvestigation(_ context.Context, incidentID int64) (Investigation, error) {
	if inv, ok := s.latest[incidentID]; ok {
		return inv, nil
	}
	return Investigation{}, model.ErrNotFound
}

// fakeIncidents is the worker's list of what to investigate.
type fakeIncidents struct{ incidents []incident.Incident }

func (f *fakeIncidents) Incidents(context.Context, incident.Filter) ([]incident.Incident, error) {
	return f.incidents, nil
}

func (f *fakeIncidents) Incident(_ context.Context, id int64) (incident.Incident, error) {
	for _, one := range f.incidents {
		if one.ID == id {
			return one, nil
		}
	}
	return incident.Incident{}, model.ErrNotFound
}

// --- fixtures ---------------------------------------------------------------

var origin = time.Date(2026, 9, 6, 10, 42, 0, 0, time.UTC)

func at(second int) time.Time { return origin.Add(time.Duration(second) * time.Second) }

func window() model.TimeRange {
	return model.TimeRange{From: origin.Add(-10 * time.Minute), To: origin.Add(10 * time.Minute)}
}

// event builds one signal event in the shape the store's projection produces.
func event(ts time.Time, kind model.EventType, service, dependency, trace string) model.SignalEvent {
	e := model.SignalEvent{
		Timestamp: ts, Type: kind, Service: service, Dependency: dependency,
		TraceID: trace, Environment: "production", Severity: model.SeverityHigh,
	}
	return e.DeriveID()
}

func node(name, kind string) model.TopologyNode {
	return model.TopologyNode{Name: name, Kind: kind}
}

func edge(client, server, connection string) model.TopologyEdge {
	return model.TopologyEdge{Client: client, Server: server, ConnectionType: connection,
		RED: model.RED{Calls: 1000, CallsPerSec: 16}}
}
