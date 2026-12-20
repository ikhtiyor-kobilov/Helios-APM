package model

import (
	"sort"
	"time"
)

// Applications: what a team ships, as opposed to what it deploys.
//
// A service is one deployable. An application is the shop, the billing
// platform, the thing on the status page — several services that succeed or
// fail together from a customer's side. It is read from service.namespace, the
// attribute OpenTelemetry gives this exact meaning, and an operator can file a
// service under another one in the registry.
//
// Its health is not an average of its services. An application is as healthy
// as the worst thing its customers are doing in it, which is its worst
// business transaction; the services' summed error rate is graded beside that
// so an application whose traffic is not traced end to end is still judged.

// TransactionCounts is how many of an application's transactions sit at each
// verdict.
type TransactionCounts struct {
	Critical int `json:"critical"`
	Warning  int `json:"warning"`
	Normal   int `json:"normal"`
	Unknown  int `json:"unknown"`
}

func (c *TransactionCounts) add(level TransactionLevel) {
	switch level {
	case TransactionCritical:
		c.Critical++
	case TransactionWarning:
		c.Warning++
	case TransactionNormal:
		c.Normal++
	default:
		c.Unknown++
	}
}

// Application is one row of the application list.
type Application struct {
	Name string `json:"name"`
	// Services are the tiers filed under it, sorted.
	Services []string `json:"services"`

	// Load and failures, summed over the services' own server spans. There is
	// no application latency: a p95 averaged across a cache and a report
	// generator describes neither, and the transactions below carry real ones.
	Calls       uint64  `json:"calls"`
	Errors      uint64  `json:"errors"`
	ErrorRate   float64 `json:"error_rate"`
	CallsPerSec float64 `json:"calls_per_sec"`

	Transactions TransactionCounts `json:"transactions"`
	Status       TransactionStatus `json:"status"`

	// RetiredSending are its retired services that still sent telemetry in
	// the window. See MarkRetiredSending.
	RetiredSending []RetiredService `json:"retired_sending,omitempty"`
}

// RetiredService is one registry row: what a restore names.
type RetiredService struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
}

// ApplicationDetail is one application and what it is made of.
type ApplicationDetail struct {
	Application
	Range TimeRange `json:"range"`
	// Tiers are the services' own rollups.
	Tiers []ServiceSummary `json:"tiers"`
	// BusinessTransactions are the transactions whose entry point is one of
	// its services, worst first.
	BusinessTransactions []BusinessTransaction `json:"business_transactions"`
	// Nodes and Edges are its part of the service map: every call into, out of
	// or inside it. A node that is not one of Services is a neighbour — another
	// application's service, or a database — and the console draws it so.
	Nodes []TopologyNode `json:"nodes"`
	Edges []TopologyEdge `json:"edges"`
}

// BuildApplications groups what the registry, the service rollups and the
// transactions say into applications.
//
// Retired services are left out, and so are services nobody filed anywhere;
// those are returned as unassigned so the console can say how much of the
// estate is not in any application rather than pretending it is all covered.
// A service registered in several environments is filed by the first entry
// that names an application.
func BuildApplications(entries []ServiceRegistryEntry, services []ServiceSummary, transactions []BusinessTransaction) ([]Application, []string) {
	appOf, known := fileServices(entries)

	apps := map[string]*Application{}
	get := func(name string) *Application {
		app, ok := apps[name]
		if !ok {
			app = &Application{Name: name}
			apps[name] = app
		}
		return app
	}
	for service, name := range appOf {
		app := get(name)
		app.Services = append(app.Services, service)
	}

	var unassigned []string
	for service := range known {
		if _, ok := appOf[service]; !ok {
			unassigned = append(unassigned, service)
		}
	}
	sort.Strings(unassigned)

	for _, summary := range services {
		name, ok := appOf[summary.Name]
		if !ok {
			continue
		}
		app := get(name)
		app.Calls += summary.Calls
		app.Errors += summary.Errors
		app.CallsPerSec += summary.CallsPerSec
	}

	worst := map[string]TransactionLevel{}
	for _, tx := range transactions {
		name, ok := appOf[tx.Service]
		if !ok {
			continue
		}
		level := TransactionUnknown
		if tx.Status != nil {
			level = tx.Status.Level
		}
		get(name).Transactions.add(level)
		if levelRank(level) > levelRank(worst[name]) {
			worst[name] = level
		}
	}

	out := make([]Application, 0, len(apps))
	for name, app := range apps {
		sort.Strings(app.Services)
		app.ErrorRate = ErrorRatio(app.Errors, app.Calls)
		// The application's own failures, graded by the same error rule a
		// transaction is: an application whose traffic is not traced end to
		// end still has an error rate.
		app.Status = GradeTransaction(BusinessTransaction{RED: RED{
			Calls: app.Calls, Errors: app.Errors, ErrorRate: app.ErrorRate,
		}})
		if levelRank(worst[name]) > levelRank(app.Status.Level) {
			app.Status.Level = worst[name]
		}
		out = append(out, *app)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := levelRank(a.Status.Level), levelRank(b.Status.Level); ra != rb {
			return ra > rb
		}
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return a.Name < b.Name
	})
	return out, unassigned
}

// MarkRetiredSending names, on each application, the retired services that
// still sent telemetry since the window began. Retiring hides a service but
// does not stop its ingest, so an application whose entry tier was retired
// read as idle — no transactions, no requests — while its map and its traces
// showed it busy, and nothing on the page said why.
func MarkRetiredSending(apps []Application, entries []ServiceRegistryEntry, since time.Time) {
	index := make(map[string]int, len(apps))
	for i := range apps {
		index[apps[i].Name] = i
	}
	for _, entry := range entries {
		if entry.RetiredAt == nil || entry.LastSeenAt.Before(since) || !entry.LastSeenAt.After(*entry.RetiredAt) {
			continue
		}
		if i, ok := index[entry.AppName()]; ok {
			apps[i].RetiredSending = append(apps[i].RetiredSending, RetiredService{Service: entry.Service, Environment: entry.Environment})
		}
	}
}

// fileServices files each service under one application. The registry keeps a
// row per (service, environment): a service is filed under the first
// application any of its live rows names, and is unassigned only when none
// does. known is every service with a live row.
func fileServices(entries []ServiceRegistryEntry) (appOf map[string]string, known map[string]struct{}) {
	appOf = make(map[string]string, len(entries))
	known = make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.RetiredAt != nil {
			continue
		}
		known[entry.Service] = struct{}{}
		if name := entry.AppName(); name != "" {
			if _, set := appOf[entry.Service]; !set {
				appOf[entry.Service] = name
			}
		}
	}
	return appOf, known
}

// UnassignedApplication names, in a URL, the services that belong to no
// application. It cannot collide with a real one: an application name is a
// service.namespace or an operator's word, and neither starts with a tilde.
const UnassignedApplication = "~unassigned"

// ApplicationMembers is the services an application holds, sorted, filed
// exactly as BuildApplications files them — the picker and the overview come
// from that, and a list must not disagree with them. ok is false when no
// service is filed under that application, so a mistyped link is a 404 rather
// than an empty page that looks like an idle application. The unassigned
// group is always there, even when it is empty.
func ApplicationMembers(entries []ServiceRegistryEntry, app string) ([]string, bool) {
	appOf, known := fileServices(entries)
	members := []string{}
	for service := range known {
		if appOf[service] == app || (app == UnassignedApplication && appOf[service] == "") {
			members = append(members, service)
		}
	}
	sort.Strings(members)
	return members, len(members) > 0 || app == UnassignedApplication
}

// IntersectServices narrows an application's members to what a caller may
// see. A nil allowed list means an unscoped caller and keeps every member;
// otherwise the answer is never nil, because a nil service list means "no
// restriction" everywhere it travels and a team that holds none of this
// application must see nothing of it, not everything.
func IntersectServices(allowed, members []string) []string {
	if allowed == nil {
		return members
	}
	permitted := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		permitted[name] = struct{}{}
	}
	kept := []string{}
	for _, name := range members {
		if _, ok := permitted[name]; ok {
			kept = append(kept, name)
		}
	}
	return kept
}

// ApplicationTopology cuts an application's part out of the service map: every
// edge with one of its services at either end, and the nodes those edges name.
func ApplicationTopology(topology Topology, services []string) ([]TopologyNode, []TopologyEdge) {
	member := make(map[string]struct{}, len(services))
	for _, service := range services {
		member[service] = struct{}{}
	}
	in := func(name string) bool { _, ok := member[name]; return ok }

	named := map[string]struct{}{}
	edges := make([]TopologyEdge, 0, len(topology.Edges))
	for _, edge := range topology.Edges {
		if in(edge.Client) || in(edge.Server) {
			edges = append(edges, edge)
			named[edge.Client] = struct{}{}
			named[edge.Server] = struct{}{}
		}
	}
	nodes := make([]TopologyNode, 0, len(named))
	for _, node := range topology.Nodes {
		if _, ok := named[node.Name]; ok || in(node.Name) {
			nodes = append(nodes, node)
		}
	}
	return nodes, edges
}
