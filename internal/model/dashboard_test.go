package model

import (
	"errors"
	"strings"
	"testing"
)

func validDashboard() Dashboard {
	return Dashboard{
		UserID: 1,
		Name:   "checkout",
		Window: "1h",
		Panels: []DashboardPanel{{
			Title:  "checkout latency",
			Kind:   PanelRED,
			Params: map[string]string{"service": "checkout"},
			Chart:  "line",
			Span:   12,
		}},
	}
}

func TestDashboard_Validate(t *testing.T) {
	if err := validDashboard().Validate(); err != nil {
		t.Fatalf("a plain dashboard was rejected: %v", err)
	}

	// A dashboard with no panels is a legitimate first save: the console
	// creates one and then adds to it.
	empty := validDashboard()
	empty.Panels = nil
	if err := empty.Validate(); err != nil {
		t.Errorf("an empty dashboard was rejected: %v", err)
	}

	cases := map[string]func(*Dashboard){
		"no owner":     func(d *Dashboard) { d.UserID = 0 },
		"no name":      func(d *Dashboard) { d.Name = "   " },
		"long name":    func(d *Dashboard) { d.Name = strings.Repeat("x", 200) },
		"long summary": func(d *Dashboard) { d.Description = strings.Repeat("x", 2000) },
		"bad window":   func(d *Dashboard) { d.Window = "yesterday" },
		"huge window":  func(d *Dashboard) { d.Window = "999d" },
		"too many panels": func(d *Dashboard) {
			d.Panels = make([]DashboardPanel, maxDashboardPanels+1)
			for i := range d.Panels {
				d.Panels[i] = validDashboard().Panels[0]
			}
		},
		"negative team": func(d *Dashboard) { team := int64(-1); d.TeamID = &team },
	}
	for name, break_ := range cases {
		d := validDashboard()
		break_(&d)
		if err := d.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error = %v, want ErrInvalid", name, err)
		}
	}
}

// A panel's parameters are the one place a stored row turns into an outbound
// query, so the closed set is enforced rather than trusted.
func TestDashboardPanel_Validate(t *testing.T) {
	ok := []DashboardPanel{
		{Kind: PanelRED, Params: map[string]string{"service": "api", "operation": "GET /x"}, Chart: "area", Span: 6},
		{Kind: PanelSLOBurndown, Params: map[string]string{"slo_id": "3"}, Chart: "stat", Span: 4},
		{Kind: PanelLogPatterns, Params: map[string]string{"service": "api", "limit": "20"}, Chart: "table", Span: 12},
		{Kind: PanelMetric, Params: map[string]string{"name": "process.cpu", "agg": "avg"}, Chart: "line", Span: 12},
		{Kind: PanelHeatmap, Params: map[string]string{"service": "api"}, Chart: "heatmap", Span: 12},
		{Kind: PanelIncidentCounts, Params: map[string]string{"status": "open"}, Chart: "stat", Span: 3},
		{Kind: PanelRequests, Params: map[string]string{"services": "gateway,orders", "entry": "1", "measure": "grades"}, Chart: "bar", Span: 12},
	}
	for _, panel := range ok {
		if err := panel.Validate(); err != nil {
			t.Errorf("%s panel was rejected: %v", panel.Kind, err)
		}
	}

	bad := map[string]DashboardPanel{
		"unknown kind":      {Kind: "sql", Params: map[string]string{}, Chart: "line", Span: 12},
		"unknown parameter": {Kind: PanelRED, Params: map[string]string{"table": "spans"}, Chart: "line", Span: 12},
		"chart the kind cannot draw": {
			Kind: PanelLogPatterns, Params: map[string]string{"service": "api"}, Chart: "heatmap", Span: 12,
		},
		"missing required parameter": {Kind: PanelMetric, Params: map[string]string{"agg": "avg"}, Chart: "line", Span: 12},
		"span too wide":              {Kind: PanelRED, Params: map[string]string{}, Chart: "line", Span: 13},
		"span too narrow":            {Kind: PanelRED, Params: map[string]string{}, Chart: "line", Span: 0},
		"oversized value": {
			Kind:   PanelRED,
			Params: map[string]string{"service": strings.Repeat("s", 1000)},
			Chart:  "line", Span: 12,
		},
		"long title": {
			Kind: PanelRED, Title: strings.Repeat("t", 300),
			Params: map[string]string{}, Chart: "line", Span: 12,
		},
	}
	for name, panel := range bad {
		if err := panel.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error = %v, want ErrInvalid", name, err)
		}
	}
}

// Normalise is what makes a reorder storable: the console sends the panels in
// the order it drew them, and positions have to come out 0..n-1 regardless of
// what the body claimed.
func TestDashboard_Normalise(t *testing.T) {
	d := Dashboard{
		UserID: 1,
		Name:   "  checkout  ",
		Panels: []DashboardPanel{
			{Kind: PanelRED, Position: 7, Chart: "line", Span: 6},
			{Kind: PanelRED, Position: 7, Chart: "", Span: 0},
		},
	}
	d.Normalise()

	if d.Name != "checkout" {
		t.Errorf("name = %q, want it trimmed", d.Name)
	}
	if d.Window != DefaultDashboardWindow {
		t.Errorf("window = %q, want the default %q", d.Window, DefaultDashboardWindow)
	}
	for i, panel := range d.Panels {
		if panel.Position != i {
			t.Errorf("panel %d has position %d", i, panel.Position)
		}
	}
	if d.Panels[1].Chart != "line" || d.Panels[1].Span != 12 {
		t.Errorf("an unset chart and span were not defaulted: %+v", d.Panels[1])
	}
	if d.Panels[0].Params == nil {
		t.Error("params is nil after normalising; it is stored as JSON and would write null")
	}
}
