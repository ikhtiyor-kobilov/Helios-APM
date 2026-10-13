package main

import (
	"fmt"
	"math/rand/v2"
)

// An estate is the shape a large organisation's telemetry has: many
// applications, each a front door and a handful of services behind it, a
// shared pool of databases and brokers, and a minority of calls that cross
// from one application into another. Generated from a seed, so two runs with
// the same flags describe the same estate and a map seen yesterday is the
// map seen today.

type service struct {
	name     string
	app      string
	language string
	// calls are indexes into estate.services.
	calls []int
	// backends are indexes into estate.backends.
	backends []int
	baseMs   float64
	errRate  float64
	routes   []string
}

type backend struct {
	name   string
	system string
	kind   string // db | messaging
	ops    []string
}

type estate struct {
	services []service
	backends []backend
	// doors are the services nothing in the estate calls: each application's
	// gateway. Traffic starts there.
	doors []int
}

var roles = []string{
	"api", "orders", "payments", "catalog", "inventory", "auth", "search", "notify",
	"billing", "ledger", "cart", "users", "pricing", "shipping", "reviews", "media",
	"fraud", "loyalty", "tax", "reports",
}

var languages = []string{"go", "java", "python", "nodejs", "dotnet"}

var dbSystems = []struct{ system, kind string }{
	{"postgresql", "db"}, {"postgresql", "db"}, {"mysql", "db"}, {"redis", "db"},
	{"mongodb", "db"}, {"kafka", "messaging"},
}

func buildEstate(seed uint64, services, apps, backends int) estate {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	if apps < 1 {
		apps = 1
	}
	if apps > services {
		apps = services
	}
	e := estate{}

	for i := 0; i < backends; i++ {
		db := dbSystems[i%len(dbSystems)]
		ops := []string{"SELECT", "INSERT", "UPDATE"}
		switch db.system {
		case "redis":
			ops = []string{"GET", "SET", "HGETALL"}
		case "kafka":
			ops = []string{"publish"}
		case "mongodb":
			ops = []string{"find", "insert", "update"}
		}
		e.backends = append(e.backends, backend{
			name:   fmt.Sprintf("%s-%03d", short(db.system), i),
			system: db.system,
			kind:   db.kind,
			ops:    ops,
		})
	}

	// Services dealt to applications as evenly as the counts allow; the
	// first of each application is its gateway.
	first := make([]int, apps)
	for a := 0; a < apps; a++ {
		count := services / apps
		if a < services%apps {
			count++
		}
		first[a] = len(e.services)
		app := fmt.Sprintf("app-%03d", a)
		for s := 0; s < count; s++ {
			name := app + "-gateway"
			if s > 0 {
				name = fmt.Sprintf("%s-%s", app, roles[(s-1)%len(roles)])
				if s > len(roles) {
					name = fmt.Sprintf("%s-%d", name, (s-1)/len(roles))
				}
			}
			svc := service{
				name:     name,
				app:      app,
				language: languages[rng.IntN(len(languages))],
				baseMs:   2 + rng.Float64()*40,
				errRate:  0.001 * rng.Float64(),
			}
			for r := 0; r < 1+rng.IntN(4); r++ {
				svc.routes = append(svc.routes, fmt.Sprintf("/%s/v1/%s", roles[rng.IntN(len(roles))], []string{"list", "get", "create", "update"}[r%4]))
			}
			e.services = append(e.services, svc)
		}
		e.doors = append(e.doors, first[a])
	}

	// A few unwell services, so a map of a thousand is not uniformly green:
	// about one in fifty fails often, one in thirty is slow.
	for i := range e.services {
		switch {
		case rng.IntN(50) == 0:
			e.services[i].errRate = 0.05 + rng.Float64()*0.25
		case rng.IntN(30) == 0:
			e.services[i].baseMs *= 8
		}
	}

	// Calls. Inside an application only forward (a DAG), the gateway always
	// calling two or three of its services; one call in five leaves the
	// application for another's gateway, never back to an earlier one, so the
	// estate has no cycles a trace could loop on.
	for a := 0; a < apps; a++ {
		lo := first[a]
		hi := len(e.services)
		if a+1 < apps {
			hi = first[a+1]
		}
		for i := lo; i < hi; i++ {
			svc := &e.services[i]
			fan := 1 + rng.IntN(2)
			if i == lo {
				fan = 2 + rng.IntN(2)
			}
			for f := 0; f < fan && i+1 < hi; f++ {
				svc.calls = appendUnique(svc.calls, i+1+rng.IntN(hi-i-1))
			}
			if a+1 < apps && rng.IntN(5) == 0 {
				svc.calls = appendUnique(svc.calls, first[a+1+rng.IntN(apps-a-1)])
			}
			if len(e.backends) > 0 && i != lo {
				// An application's services share its few databases.
				svc.backends = appendUnique(svc.backends, (a*2+rng.IntN(3))%len(e.backends))
				if rng.IntN(4) == 0 {
					svc.backends = appendUnique(svc.backends, rng.IntN(len(e.backends)))
				}
			}
		}
	}
	return e
}

func appendUnique(list []int, v int) []int {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func short(system string) string {
	switch system {
	case "postgresql":
		return "pg"
	case "mongodb":
		return "mongo"
	default:
		return system
	}
}
