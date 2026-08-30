package main

import (
	"fmt"
	"sort"
	"time"
)

// The demo topology is declarative on purpose. One binary serves every role,
// selected by HELIOS_DEMO_ROLE, so the shape of the system lives in this file
// rather than being spread across six near-identical services.
//
//	loadgen -> edge-gateway -> auth
//	                        -> checkout -> payment   -> auth
//	                                                 -> postgres
//	                                    -> inventory -> postgres
//	                                    -> notification (async publish)

// Downstream is a call this endpoint makes to another service.
type Downstream struct {
	Service string
	Method  string
	Path    string
	// Probability that the call happens at all, 0 to 1. Values below 1 make the
	// service graph look like a real one, where not every request takes every
	// branch.
	Probability float64
}

// Query is simulated database work. The statement is real and runs against the
// demo schema, so the resulting spans carry genuine db.statement values.
type Query struct {
	Operation string
	Statement string
	Table     string
	// Args names the value generator for each $N placeholder, in order. It is
	// declared rather than inferred because guessing arguments from the
	// operation silently breaks any statement that takes a different number of
	// them; TestTopology_QueryArgsMatchPlaceholders keeps the two in step.
	Args []string
}

// CacheOp is simulated Redis work.
type CacheOp struct {
	Operation string
	Key       string
}

// Endpoint is one route a role serves.
type Endpoint struct {
	Method string
	Path   string
	// BaseLatency is the work the service does itself, before downstream calls.
	BaseLatency time.Duration
	Jitter      time.Duration
	Queries     []Query
	CacheOps    []CacheOp
	Calls       []Downstream
	// Publish emits a messaging producer span rather than an HTTP call.
	Publish string
}

// Role is one demo service.
type Role struct {
	Name      string
	Version   string
	Endpoints []Endpoint
}

func (r Role) endpoint(method, path string) (Endpoint, bool) {
	for _, e := range r.Endpoints {
		if e.Method == method && e.Path == path {
			return e, true
		}
	}
	return Endpoint{}, false
}

var roles = map[string]Role{
	"edge-gateway": {
		Name:    "edge-gateway",
		Version: "v1.8.0",
		Endpoints: []Endpoint{
			{
				Method: "POST", Path: "/api/checkout",
				BaseLatency: 3 * time.Millisecond, Jitter: 2 * time.Millisecond,
				Calls: []Downstream{
					{Service: "auth", Method: "GET", Path: "/verify", Probability: 1},
					{Service: "checkout", Method: "POST", Path: "/checkout", Probability: 1},
				},
			},
			{
				Method: "GET", Path: "/api/products",
				BaseLatency: 2 * time.Millisecond, Jitter: 2 * time.Millisecond,
				Calls: []Downstream{
					{Service: "inventory", Method: "GET", Path: "/items", Probability: 1},
				},
			},
		},
	},

	"checkout": {
		Name:    "checkout",
		Version: "v3.2.0",
		Endpoints: []Endpoint{
			{
				Method: "POST", Path: "/checkout",
				BaseLatency: 6 * time.Millisecond, Jitter: 4 * time.Millisecond,
				Queries: []Query{
					{Operation: "SELECT", Table: "carts",
						Statement: "SELECT id, total_cents FROM carts WHERE customer_id = $1 LIMIT 1",
						Args:      []string{"customer"}},
				},
				Calls: []Downstream{
					{Service: "inventory", Method: "POST", Path: "/reserve", Probability: 1},
					{Service: "payment", Method: "POST", Path: "/charge", Probability: 1},
					{Service: "notification", Method: "POST", Path: "/notify", Probability: 0.7},
				},
			},
		},
	},

	"payment": {
		Name:    "payment",
		Version: "v2.4.0",
		Endpoints: []Endpoint{
			{
				Method: "POST", Path: "/charge",
				BaseLatency: 4 * time.Millisecond, Jitter: 3 * time.Millisecond,
				Queries: []Query{
					{Operation: "SELECT", Table: "orders",
						Statement: "SELECT id, status FROM orders WHERE customer_id = $1 ORDER BY created_at DESC LIMIT 1",
						Args:      []string{"customer"}},
					{Operation: "INSERT", Table: "payments",
						Statement: "INSERT INTO payments (customer_id, amount_cents, status) VALUES ($1, $2, $3)",
						Args:      []string{"customer", "amount", "status"}},
				},
				Calls: []Downstream{
					{Service: "auth", Method: "GET", Path: "/verify", Probability: 0.3},
				},
			},
		},
	},

	"inventory": {
		Name:    "inventory",
		Version: "v1.5.2",
		Endpoints: []Endpoint{
			{
				Method: "GET", Path: "/items",
				BaseLatency: 3 * time.Millisecond, Jitter: 3 * time.Millisecond,
				Queries: []Query{
					{Operation: "SELECT", Table: "items",
						Statement: "SELECT sku, name, price_cents FROM items LIMIT 20"},
				},
			},
			{
				Method: "POST", Path: "/reserve",
				BaseLatency: 5 * time.Millisecond, Jitter: 3 * time.Millisecond,
				Queries: []Query{
					{Operation: "UPDATE", Table: "stock",
						Statement: "UPDATE stock SET reserved = reserved + 1 WHERE sku = $1",
						Args:      []string{"sku"}},
				},
			},
		},
	},

	"auth": {
		Name:    "auth",
		Version: "v4.0.1",
		Endpoints: []Endpoint{
			{
				Method: "GET", Path: "/verify",
				BaseLatency: 1 * time.Millisecond, Jitter: 1 * time.Millisecond,
				CacheOps: []CacheOp{{Operation: "GET", Key: "session"}},
			},
		},
	},

	"notification": {
		Name:    "notification",
		Version: "v0.9.4",
		Endpoints: []Endpoint{
			{
				Method: "POST", Path: "/notify",
				BaseLatency: 2 * time.Millisecond, Jitter: 2 * time.Millisecond,
				Publish: "order-events",
			},
		},
	},
}

func roleByName(name string) (Role, error) {
	r, ok := roles[name]
	if !ok {
		return Role{}, fmt.Errorf("unknown role %q; known roles are %v", name, roleNames())
	}
	return r, nil
}

func roleNames() []string {
	names := make([]string, 0, len(roles))
	for name := range roles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
