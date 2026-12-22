package model

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Dashboard is a page somebody built from charts of their own choosing: the
// services and metrics they watch, side by side, on the console's window.
//
// A panel holds what to draw, never the data: every panel is read through the
// same endpoints as the rest of the console (/metrics/red, /metrics/query), so
// a dashboard shared with somebody scoped to fewer services shows them only
// what they may see; the panels of the others are left out of their answer.
type Dashboard struct {
	ID      int64            `json:"id"`
	Name    string           `json:"name"`
	Panels  []DashboardPanel `json:"panels"`
	Shared  bool             `json:"shared"`
	OwnerID int64            `json:"owner_id"`
	// Owner is the owner's name as the list shows it; read-only.
	Owner     string    `json:"owner"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DashboardPanel is one chart.
//
// Kind "red" is a service's requests, errors or latency (Signal), or every
// visible service summed when Service is empty. Kind "metric" is one metric by
// name, optionally one service's, aggregated as Aggregation.
type DashboardPanel struct {
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Service     string `json:"service,omitempty"`
	Signal      string `json:"signal,omitempty"`
	Metric      string `json:"metric,omitempty"`
	Aggregation string `json:"agg,omitempty"`
	// Wide spans the page; otherwise two panels share a row.
	Wide bool `json:"wide,omitempty"`
}

// MaxDashboardPanels bounds one dashboard: each panel is a query on every
// refresh, and past two dozen the page is slower than the pages it replaces.
const MaxDashboardPanels = 24

// Normalize trims what a form leaves around its values.
func (d *Dashboard) Normalize() {
	d.Name = strings.TrimSpace(d.Name)
	for i := range d.Panels {
		p := &d.Panels[i]
		p.Kind, p.Title, p.Service = strings.TrimSpace(p.Kind), strings.TrimSpace(p.Title), strings.TrimSpace(p.Service)
		p.Signal, p.Metric, p.Aggregation = strings.TrimSpace(p.Signal), strings.TrimSpace(p.Metric), strings.TrimSpace(p.Aggregation)
	}
	if d.Panels == nil {
		d.Panels = []DashboardPanel{}
	}
}

// Validate refuses a dashboard the console could not draw.
func (d Dashboard) Validate() error {
	if d.Name == "" || len(d.Name) > 80 {
		return fmt.Errorf("%w: a dashboard needs a name of at most 80 characters", ErrInvalid)
	}
	if len(d.Panels) > MaxDashboardPanels {
		return fmt.Errorf("%w: a dashboard holds at most %d panels", ErrInvalid, MaxDashboardPanels)
	}
	for i, p := range d.Panels {
		if err := p.validate(); err != nil {
			return fmt.Errorf("%w: panel %d: %s", ErrInvalid, i+1, err.Error())
		}
	}
	return nil
}

func (p DashboardPanel) validate() error {
	for _, text := range []string{p.Title, p.Service, p.Metric} {
		if len(text) > 256 {
			return fmt.Errorf("a value is longer than 256 characters")
		}
		for _, r := range text {
			if unicode.IsControl(r) {
				return fmt.Errorf("a value has a character it cannot have")
			}
		}
	}
	switch p.Kind {
	case "red":
		switch p.Signal {
		case "rate", "errors", "latency":
			return nil
		}
		return fmt.Errorf("signal must be rate, errors or latency")
	case "metric":
		if p.Metric == "" {
			return fmt.Errorf("a metric panel needs a metric name")
		}
		if p.Aggregation != "" && !ValidMetricAggregation(p.Aggregation) {
			return fmt.Errorf("agg must be avg, sum, min, max or quantile")
		}
		return nil
	}
	return fmt.Errorf("kind must be red or metric")
}
