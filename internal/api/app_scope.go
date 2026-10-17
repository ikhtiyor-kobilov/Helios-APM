package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/model"
)

// The selected application.
//
// The console carries it in the URL as ?app=, next to the window and the
// environment, and every list a page shows narrows to it. It is a view and not
// a boundary: a team's scope is what a caller may see, the application is what
// they asked to look at, and the two are intersected rather than one replacing
// the other. That is also why it is never folded into AllowedServices — the
// detail endpoints read that list to decide what to hide, and a trace that
// crosses from one application into another must stay whole when it is opened
// from inside the first.

// appView is one read of the registry for one request's application.
type appView struct {
	// name is the ?app= value; empty when the request named none.
	name string
	// members is the application's services the caller may see.
	members []string
	// entries is the registry the members were read from, for the callers
	// that also need to say which application some other service is in.
	entries []model.ServiceRegistryEntry
}

// readAppView resolves ?app= against the registry. A request without one
// answers the zero view; an application nobody reports under is a 404, the
// answer a mistyped service name gets.
func (s *Server) readAppView(r *http.Request) (appView, error) {
	q := r.URL.Query()
	name := q.Get("app")
	if name == "" {
		return appView{}, nil
	}
	if s.registry == nil {
		return appView{}, notFound("no application %s", name)
	}
	entries, err := s.registry.Registry(r.Context(), q.Get("env"))
	if err != nil {
		return appView{}, err
	}
	members, ok := model.ApplicationMembers(entries, name)
	if !ok {
		return appView{}, notFound("no application %s", name)
	}
	return appView{
		name:    name,
		members: model.IntersectServices(principal(r).AllowedServices(), members),
		entries: entries,
	}, nil
}

// appServices is the selected application's services the caller may see, or
// nil when the request selects none. A request that names a service asks
// about that service, whatever is selected: a service page reached from inside
// one application can be about a service of another, and narrowing it to the
// selection would answer with nothing.
func (s *Server) appServices(r *http.Request) ([]string, error) {
	if r.URL.Query().Get("service") != "" {
		return nil, nil
	}
	view, err := s.readAppView(r)
	if err != nil || view.name == "" {
		return nil, err
	}
	return view.members, nil
}

// viewServices is the service list a list or aggregate endpoint filters by:
// the caller's team scope, narrowed to the selected application when there is
// one. Nil still means unrestricted, exactly as AllowedServices does; an
// application none of whose services the caller may see is an empty list.
func (s *Server) viewServices(r *http.Request) ([]string, error) {
	members, err := s.appServices(r)
	if err != nil {
		return nil, err
	}
	if members == nil {
		return principal(r).AllowedServices(), nil
	}
	return members, nil
}

// applicationMap cuts an estate-wide map down to one application: its
// services, and whatever they call or are called by. A neighbour that is a
// service of some other application is kept and marked as the boundary, so
// the map shows where the application ends instead of pretending it is alone.
func applicationMap(topo model.Topology, view appView) model.Topology {
	appOf := make(map[string]string, len(view.entries))
	for _, entry := range view.entries {
		if entry.RetiredAt == nil {
			appOf[entry.Service] = entry.AppName()
		}
	}
	member := make(map[string]struct{}, len(view.members))
	for _, name := range view.members {
		member[name] = struct{}{}
	}

	topo.Nodes, topo.Edges = model.ApplicationTopology(topo, view.members)
	for i := range topo.Nodes {
		node := &topo.Nodes[i]
		if node.Kind == model.NodeInfrastructure {
			continue
		}
		node.Application = appOf[node.Name]
		if node.Application == "" {
			node.Application = model.UnassignedApplication
		}
		_, inside := member[node.Name]
		node.Boundary = !inside
	}
	return topo
}

// databaseNamer is what a store offers when it can say which databases an
// application calls. Optional, so a store without it still draws the map —
// the nodes keep their engine's name.
type databaseNamer interface {
	DatabaseNames(ctx context.Context, f model.DatabaseNamesFilter) (map[string][]string, error)
}

// labelDatabases puts the application's database names on its map's
// infrastructure nodes. Names are labels only: the node's Name, which
// investigations and issue fingerprints join on, is left as it is. Best
// effort for the same reason — the read scans spans, the slowest thing a map
// asks for over a long window, and a map without labels beats no map.
func (s *Server) labelDatabases(ctx context.Context, topo *model.Topology, window model.TimeRange, env string, members []string) {
	namer, ok := s.store.(databaseNamer)
	if !ok {
		return
	}
	names, err := namer.DatabaseNames(ctx, model.DatabaseNamesFilter{Range: window, Environment: env, Services: members})
	if err != nil {
		s.logger.Warn("could not read an application's database names; drawing its map without them", "error", err)
		return
	}
	for i := range topo.Nodes {
		node := &topo.Nodes[i]
		if node.Kind == model.NodeInfrastructure {
			node.Databases = names[node.Name]
		}
	}
}
