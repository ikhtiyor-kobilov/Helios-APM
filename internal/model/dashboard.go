package model

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Dashboards: several of the console's questions on one screen, sharing one
// window.
//
// A dashboard is an ordered list of panels plus a default window, and
// deliberately nothing else. There is no query language and no external data
// source: a panel's source is one of the queries the API already answers,
// chosen from the closed set below. A text box accepting SQL would make the
// ClickHouse schema a public API that could never be migrated, and a second
// backend would need credentials, per-source scoping and a partial-failure
// story that nobody has designed.

// PanelKind is a panel's source. Each maps to exactly one endpoint that
// already exists, is already scoped and is already tested.
type PanelKind string

const (
	// PanelRED is the rollup every service page draws: calls, errors, latency.
	PanelRED PanelKind = "red"
	// PanelSLOBurndown is one objective's remaining error budget.
	PanelSLOBurndown PanelKind = "slo_burndown"
	// PanelLogPatterns is the grouped log volume — what is being logged, not
	// the lines themselves.
	PanelLogPatterns PanelKind = "log_patterns"
	// PanelMetric is the metric explorer's query.
	PanelMetric PanelKind = "metric"
	// PanelHeatmap is the latency distribution over time.
	PanelHeatmap PanelKind = "heatmap"
	// PanelIncidentCounts is how many incidents are open, by status.
	PanelIncidentCounts PanelKind = "incident_counts"
	// PanelRequests is requests graded one by one — normal, slow, very slow,
	// stalled, failed, with 4xx, 5xx and suspicious beside them — from
	// /requests/summary: the same answer the map's side panel draws.
	PanelRequests PanelKind = "requests"
)

// panelSource describes what one kind accepts.
//
// Keeping this in Go rather than in a CHECK constraint means adding a source is
// a code change with a test beside it, not a migration on a live table. It is
// also the reason a stored panel can never issue a request the console would
// not have made: the keys are a closed set, so a row edited in the database
// cannot smuggle a parameter into an outbound query.
type panelSource struct {
	required []string
	optional []string
	charts   []string
}

var panelSources = map[PanelKind]panelSource{
	PanelRED: {
		// `measure` picks which field of the response is drawn — calls,
		// errors or latency — rather than being sent to the API. It is a
		// panel parameter because it is part of what the panel *is*, and the
		// endpoint returns all three in one answer.
		optional: []string{"service", "operation", "kind", "measure"},
		charts:   []string{"line", "area", "stat"},
	},
	PanelSLOBurndown: {
		required: []string{"slo_id"},
		charts:   []string{"line", "stat"},
	},
	PanelLogPatterns: {
		// No level: /logs/patterns filters by service and window only, and a
		// parameter the endpoint ignores is a control that silently does
		// nothing.
		optional: []string{"service", "limit"},
		charts:   []string{"table", "bar"},
	},
	PanelMetric: {
		required: []string{"name"},
		optional: []string{"service", "agg", "group_by", "quantile"},
		charts:   []string{"line", "area", "stat"},
	},
	PanelHeatmap: {
		required: []string{"service"},
		optional: []string{"operation"},
		charts:   []string{"heatmap"},
	},
	PanelIncidentCounts: {
		optional: []string{"status", "service"},
		charts:   []string{"stat", "table"},
	},
	PanelRequests: {
		// `services` is a comma-separated list, `entry` counts trace roots
		// only, and `measure` picks what is drawn (grades, load, response,
		// errors) — read by the console, as RED's is.
		optional: []string{"services", "operation", "entry", "measure"},
		charts:   []string{"bar", "line", "area", "stat", "table"},
	},
}

// PanelKinds lists the sources in a stable order, for the console's picker and
// for the tests that assert the set has not quietly grown.
func PanelKinds() []PanelKind {
	kinds := make([]PanelKind, 0, len(panelSources))
	for kind := range panelSources {
		kinds = append(kinds, kind)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
	return kinds
}

// PanelSourceInfo describes one source, so the console can build a panel form
// from what the server accepts instead of carrying its own copy of the list.
// Two copies of a closed set is two copies that drift, and the one that drifts
// is always the one that produces a 400 nobody can explain.
type PanelSourceInfo struct {
	Kind     PanelKind `json:"kind"`
	Required []string  `json:"required"`
	Optional []string  `json:"optional"`
	Charts   []string  `json:"charts"`
}

// PanelSourceCatalogue is the whole set, in a stable order.
func PanelSourceCatalogue() []PanelSourceInfo {
	catalogue := make([]PanelSourceInfo, 0, len(panelSources))
	for _, kind := range PanelKinds() {
		source := panelSources[kind]
		catalogue = append(catalogue, PanelSourceInfo{
			Kind: kind,
			// Never nil: these are rendered as lists, and a null would make
			// every consumer write the same guard.
			Required: append([]string{}, source.required...),
			Optional: append([]string{}, source.optional...),
			Charts:   append([]string{}, source.charts...),
		})
	}
	return catalogue
}

// PanelCharts returns the chart types a kind can be drawn as, or nil for an
// unknown kind.
func PanelCharts(kind PanelKind) []string {
	source, ok := panelSources[kind]
	if !ok {
		return nil
	}
	return append([]string(nil), source.charts...)
}

const (
	maxDashboardName    = 80
	maxDashboardSummary = 500
	// maxDashboardPanels bounds one screen. Thirty panels is already more than
	// anyone reads at once, and each one is a request when the dashboard opens.
	maxDashboardPanels = 30
	maxPanelTitle      = 120
	maxPanelParam      = 200
	// maxDashboardWindow is the widest default a dashboard may store. A
	// dashboard is a morning glance; a quarter-long window is a report, and it
	// would open by asking ClickHouse for a quarter of spans.
	maxDashboardWindow = 30 * 24 * time.Hour
	// DefaultDashboardWindow is what an unset window becomes.
	DefaultDashboardWindow = "1h"
	// DefaultPanelSpan is a full-width panel, out of twelve columns.
	DefaultPanelSpan = 12
)

// windowPattern is a relative window: a count and a unit. Deliberately not the
// console's preset list — the server should not have to be redeployed because
// the picker gained "4h" — but not free-form either, since the string is
// resolved into a query window.
var windowPattern = regexp.MustCompile(`^([0-9]{1,4})(s|m|h|d)$`)

// DashboardPanel is one panel: a source, its parameters and a chart type.
type DashboardPanel struct {
	ID int64 `json:"id"`
	// Position is the panel's place in the list, normalised to 0..n-1 on
	// write. The body's value is a hint about order, not an identity.
	Position int       `json:"position"`
	Title    string    `json:"title"`
	Kind     PanelKind `json:"kind"`
	// Params are the source's parameters. A flat string map rather than a
	// typed struct per kind: they differ per kind, they all end up in a query
	// string, and a typed shape would need a migration and a version
	// negotiation every time a source grew a control.
	Params map[string]string `json:"params"`
	Chart  string            `json:"chart"`
	// Span is the panel's width in columns out of twelve.
	Span int `json:"span"`
}

// Dashboard is an ordered list of panels plus the window they are asked over.
type Dashboard struct {
	ID int64 `json:"id"`
	// UserID is the owner and the only account that may write. It is json:"-"
	// for the same reason a saved view's is: the owner comes from the session,
	// and a body that could name one would be a body that could plant a
	// dashboard in somebody else's list.
	UserID int64 `json:"-"`
	// TeamID, when set, makes the dashboard readable by that team's members.
	// Writes stay with the owner: this is a visibility flag, not an ACL.
	TeamID      *int64 `json:"team_id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Window is the default relative range, e.g. "15m". The console's picker
	// overrides it for the current visit; storing it means opening a dashboard
	// asks the same question it asked yesterday.
	Window    string           `json:"window"`
	Panels    []DashboardPanel `json:"panels"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

// Normalise trims the free text and fills in what the console may leave unset,
// so that Validate and the store see one shape.
//
// Positions are renumbered from the order the panels arrive in rather than
// from the position field: the console sends them in the order it drew them,
// and a reorder that trusted the claimed numbers would need them to be unique,
// which a drag across two slots is briefly not.
func (d *Dashboard) Normalise() {
	d.Name = strings.TrimSpace(d.Name)
	d.Description = strings.TrimSpace(d.Description)
	d.Window = strings.TrimSpace(d.Window)
	if d.Window == "" {
		d.Window = DefaultDashboardWindow
	}
	if d.TeamID != nil && *d.TeamID == 0 {
		// An explicit zero from a form is "no team", not team zero.
		d.TeamID = nil
	}
	for i := range d.Panels {
		panel := &d.Panels[i]
		panel.Position = i
		panel.Title = strings.TrimSpace(panel.Title)
		if panel.Params == nil {
			// Stored as JSON: a nil map would write null, and every reader
			// would then need the same nil check.
			panel.Params = map[string]string{}
		}
		if panel.Chart == "" {
			if charts := PanelCharts(panel.Kind); len(charts) > 0 {
				panel.Chart = charts[0]
			}
		}
		if panel.Span == 0 {
			panel.Span = DefaultPanelSpan
		}
	}
}

// Validate checks a dashboard and every panel on it before it is stored.
func (d Dashboard) Validate() error {
	if d.UserID <= 0 {
		return fmt.Errorf("%w: a dashboard belongs to somebody", ErrInvalid)
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("%w: a dashboard needs a name", ErrInvalid)
	}
	if len(d.Name) > maxDashboardName {
		return fmt.Errorf("%w: a name is at most %d characters", ErrInvalid, maxDashboardName)
	}
	if len(d.Description) > maxDashboardSummary {
		return fmt.Errorf("%w: a description is at most %d characters", ErrInvalid, maxDashboardSummary)
	}
	if d.TeamID != nil && *d.TeamID <= 0 {
		return fmt.Errorf("%w: a team id is a positive integer", ErrInvalid)
	}
	if err := validateWindow(d.Window); err != nil {
		return err
	}
	if len(d.Panels) > maxDashboardPanels {
		return fmt.Errorf("%w: at most %d panels on one dashboard", ErrInvalid, maxDashboardPanels)
	}
	for i, panel := range d.Panels {
		if err := panel.Validate(); err != nil {
			return fmt.Errorf("panel %d: %w", i+1, err)
		}
	}
	return nil
}

// validateWindow accepts a relative range and refuses anything that would turn
// opening a dashboard into a quarter-wide scan.
func validateWindow(window string) error {
	if window == "" {
		// Normalise fills this in; reaching Validate empty means the caller
		// skipped it, and defaulting silently here would hide that.
		return fmt.Errorf("%w: a dashboard needs a window", ErrInvalid)
	}
	match := windowPattern.FindStringSubmatch(window)
	if match == nil {
		return fmt.Errorf("%w: %q is not a window like 15m, 6h or 7d", ErrInvalid, window)
	}
	count, err := strconv.Atoi(match[1])
	if err != nil || count <= 0 {
		return fmt.Errorf("%w: %q is not a positive window", ErrInvalid, window)
	}
	units := map[string]time.Duration{
		"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour,
	}
	if time.Duration(count)*units[match[2]] > maxDashboardWindow {
		return fmt.Errorf("%w: a dashboard window is at most %s", ErrInvalid, maxDashboardWindow)
	}
	return nil
}

// Validate checks one panel.
func (p DashboardPanel) Validate() error {
	source, known := panelSources[p.Kind]
	if !known {
		return fmt.Errorf("%w: %q is not a panel source", ErrInvalid, p.Kind)
	}
	if len(p.Title) > maxPanelTitle {
		return fmt.Errorf("%w: a panel title is at most %d characters", ErrInvalid, maxPanelTitle)
	}
	if p.Span < 1 || p.Span > 12 {
		return fmt.Errorf("%w: a panel spans between 1 and 12 columns", ErrInvalid)
	}
	if !contains(source.charts, p.Chart) {
		return fmt.Errorf("%w: a %s panel cannot be drawn as %q", ErrInvalid, p.Kind, p.Chart)
	}
	for _, key := range source.required {
		if strings.TrimSpace(p.Params[key]) == "" {
			return fmt.Errorf("%w: a %s panel needs %q", ErrInvalid, p.Kind, key)
		}
	}
	for key, value := range p.Params {
		if !contains(source.required, key) && !contains(source.optional, key) {
			return fmt.Errorf("%w: a %s panel has no %q parameter", ErrInvalid, p.Kind, key)
		}
		if len(value) > maxPanelParam {
			return fmt.Errorf("%w: %q is too long for a panel parameter", ErrInvalid, key)
		}
	}
	return nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// DashboardPatch edits a dashboard. Nil fields are left alone, so a rename does
// not blank a description and a panel edit does not move the dashboard out of
// its team.
type DashboardPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Window      *string `json:"window"`
	// TeamID pointing at 0 unshares the dashboard. A separate "clear" flag
	// would be a second way to say the same thing, and JSON has no way to tell
	// an absent pointer from a null one without a custom unmarshaller.
	TeamID *int64 `json:"team_id"`
	// Panels, when present, replaces the whole list. A dashboard is edited as
	// a document; there is no per-panel patch.
	Panels *[]DashboardPanel `json:"panels"`
}

// ApplyTo merges the patch into a dashboard read from the store.
func (p DashboardPatch) ApplyTo(d *Dashboard) {
	if p.Name != nil {
		d.Name = *p.Name
	}
	if p.Description != nil {
		d.Description = *p.Description
	}
	if p.Window != nil {
		d.Window = *p.Window
	}
	if p.TeamID != nil {
		if *p.TeamID == 0 {
			d.TeamID = nil
		} else {
			team := *p.TeamID
			d.TeamID = &team
		}
	}
	if p.Panels != nil {
		d.Panels = *p.Panels
	}
}
