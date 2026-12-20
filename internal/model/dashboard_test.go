package model

import (
	"errors"
	"strings"
	"testing"
)

func TestDashboardValidate(t *testing.T) {
	good := Dashboard{Name: " checkout ", Panels: []DashboardPanel{
		{Kind: "red", Service: "checkout", Signal: "latency"},
		{Kind: "red", Signal: "rate", Wide: true},
		{Kind: "metric", Metric: "process.cpu.utilization", Service: "orders", Aggregation: "max"},
	}}
	good.Normalize()
	if err := good.Validate(); err != nil || good.Name != "checkout" {
		t.Fatalf("Validate = %v, name %q", err, good.Name)
	}
	empty := Dashboard{Name: "new"}
	empty.Normalize()
	if err := empty.Validate(); err != nil || empty.Panels == nil {
		t.Fatalf("a new dashboard starts empty: %v, panels %v", err, empty.Panels)
	}

	for name, bad := range map[string]Dashboard{
		"name":   {Name: ""},
		"long":   {Name: strings.Repeat("x", 81)},
		"kind":   {Name: "x", Panels: []DashboardPanel{{Kind: "pie"}}},
		"signal": {Name: "x", Panels: []DashboardPanel{{Kind: "red", Signal: "cpu"}}},
		"metric": {Name: "x", Panels: []DashboardPanel{{Kind: "metric"}}},
		"agg":    {Name: "x", Panels: []DashboardPanel{{Kind: "metric", Metric: "m", Aggregation: "median"}}},
		"ctl":    {Name: "x", Panels: []DashboardPanel{{Kind: "red", Signal: "rate", Title: "a\nb"}}},
		"many":   {Name: "x", Panels: make([]DashboardPanel, MaxDashboardPanels+1)},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Validate = %v, want ErrInvalid", name, err)
		}
	}
}
