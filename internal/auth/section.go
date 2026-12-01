package auth

import (
	"fmt"
	"slices"
	"strings"
)

// A role says what somebody may do. A section says which parts of the console
// they are shown: an outside contractor may be an editor of alerts and have no
// business reading log bodies. It only ever takes away, so an account nobody has
// touched keeps exactly what its role gives.
//
// It is enforced on the API, against the route's pattern, because a section hidden
// only in the console is one curl away.
type Section string

const (
	SectionMap            Section = "map"
	SectionTransactions   Section = "transactions"
	SectionTraces         Section = "traces"
	SectionErrors         Section = "errors"
	SectionPerformance    Section = "performance"
	SectionDatabases      Section = "databases"
	SectionLogs           Section = "logs"
	SectionMetrics        Section = "metrics"
	SectionInfrastructure Section = "infrastructure"
	SectionChanges        Section = "changes"
	SectionAlerts         Section = "alerts"
	SectionIncidents      Section = "incidents"
	SectionDashboards     Section = "dashboards"
	SectionRCA            Section = "rca"
	// SectionExperience is real user monitoring: what people lived through in
	// their browser or on their phone (a classic APM's End User Monitoring).
	SectionExperience Section = "experience"
)

// AllSections lists every section in the order the console shows them.
func AllSections() []Section {
	return []Section{
		SectionMap, SectionTransactions, SectionTraces, SectionErrors, SectionPerformance,
		SectionDatabases, SectionLogs, SectionMetrics, SectionInfrastructure, SectionChanges,
		SectionAlerts, SectionIncidents, SectionDashboards, SectionRCA, SectionExperience,
	}
}

// ParseSections refuses a name this build does not know and drops repeats, so a
// typo in an access form is an error rather than a section left open.
func ParseSections(names []string) ([]Section, error) {
	out := make([]Section, 0, len(names))
	for _, name := range names {
		section := Section(name)
		if !slices.Contains(AllSections(), section) {
			return nil, fmt.Errorf("auth: unknown section %q", name)
		}
		if !slices.Contains(out, section) {
			out = append(out, section)
		}
	}
	return out, nil
}

// Which section a route's data belongs to, by its pattern below /api/v1/. First
// match wins, so the longer paths come first. A route in none of them is what
// every page needs to draw at all: the service list, the request rollups, an
// account's own settings.
var sectionRoutes = []struct {
	prefix  string
	section Section
}{
	{"logs/root-cause", SectionRCA},
	{"rca", SectionRCA},
	{"services/{name}/explain", SectionRCA},
	{"services/{name}/playbook", SectionRCA},

	// The tier list reads these too, so they are not the map's alone.
	{"topology/nodes", ""},
	{"topology", SectionMap},
	{"edges/", SectionMap},

	{"transactions", SectionTransactions},
	{"transaction-rules", SectionTransactions},
	{"transaction-thresholds", SectionTransactions},

	{"traces", SectionTraces},
	{"analysis/", SectionTraces},

	{"errors", SectionErrors},
	{"error-rules", SectionErrors},

	{"anomalies", SectionPerformance},
	{"predictions", SectionPerformance},

	{"databases", SectionDatabases},
	{"backends", SectionDatabases},

	{"logs", SectionLogs},

	{"metrics/names", SectionMetrics},
	{"metrics/series", SectionMetrics},
	{"metrics/query", SectionMetrics},

	{"infrastructure", SectionInfrastructure},
	{"resources", SectionInfrastructure},

	{"changes", SectionChanges},

	{"alerts", SectionAlerts},
	{"alert-rules", SectionAlerts},
	{"alert-policies", SectionAlerts},
	{"silences", SectionAlerts},
	{"synthetic-checks", SectionAlerts},

	{"incidents", SectionIncidents},
	{"issues", SectionIncidents},

	{"dashboards", SectionDashboards},
	{"panel-sources", SectionDashboards},

	// The app list and the console's own agent settings are part of no
	// section: Administration and every page's start-up read them.
	{"rum/apps", ""},
	{"rum/console", ""},
	{"rum/", SectionExperience},
}

// SectionOfRoute names the section an API route pattern is part of, or "" for a
// route that is part of none.
func SectionOfRoute(pattern string) Section {
	path, ok := strings.CutPrefix(pattern, "/api/v1/")
	if !ok {
		return ""
	}
	for _, route := range sectionRoutes {
		if !strings.HasPrefix(path, route.prefix) {
			continue
		}
		// "logs" must not claim "logstash", "alerts" must not claim "alerts-x".
		rest := path[len(route.prefix):]
		if strings.HasSuffix(route.prefix, "/") || rest == "" || rest[0] == '/' {
			return route.section
		}
	}
	return ""
}

// CanSeeSection reports whether this principal is shown the section. An instance
// operator is never narrowed, for the reason AllowedServices gives, and a key is
// narrowed by its scopes instead.
func (p *Principal) CanSeeSection(section Section) bool {
	if p == nil {
		return false
	}
	if section == "" || p.Kind != KindUser || p.Role.AtLeast(RoleAdmin) {
		return true
	}
	return !slices.Contains(p.DeniedSections, section)
}
