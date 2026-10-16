package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

var journey = model.Journey{
	Name:          "checkout",
	WindowMinutes: 30,
	Steps: []model.JourneyStep{
		{Service: "web", Transaction: "GET /cart"},
		{Service: "api", Transaction: "POST /checkout/{id}"},
		{Service: "api", Transaction: "POST /pay"},
	},
}

func TestBuildJourneyFunnelQuery(t *testing.T) {
	f := model.JourneyFilter{Range: window, Environment: "production", UserAttributes: model.DefaultUserAttributes}
	sql, args := buildJourneyFunnelQuery("helios", journey, f)
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "windowFunnel(1800)(at, (service = ? AND name = ?), (service = ? AND name = ?), (service = ? AND name = ?))") {
		t.Errorf("the funnel is not one condition per step over a 30-minute window:\n%s", sql)
	}
	if !strings.Contains(sql, entryPredicate) {
		t.Errorf("the funnel reads more than entry points:\n%s", sql)
	}
	// The step conditions come first in the text, so their values come first.
	if args[0] != "web" || args[1] != "GET /cart" || args[5] != "POST /pay" {
		t.Errorf("args out of order: %v", args[:6])
	}

	sql, args = buildJourneyCoverageQuery("helios", journey.Steps[0], f)
	assertBindable(t, sql, args)
	if args[len(args)-1] != "GET /cart" {
		t.Errorf("coverage is not of the first step: %v", args)
	}
}
