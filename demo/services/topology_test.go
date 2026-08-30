package main

import "testing"

func TestTopology_EveryDownstreamServiceExists(t *testing.T) {
	// A call to a service that is not in the topology would show up as a
	// permanent connection error in the demo, which looks like a product bug.
	for name, role := range roles {
		for _, endpoint := range role.Endpoints {
			for _, call := range endpoint.Calls {
				target, ok := roles[call.Service]
				if !ok {
					t.Errorf("%s %s %s calls unknown service %q",
						name, endpoint.Method, endpoint.Path, call.Service)
					continue
				}
				if _, ok := target.endpoint(call.Method, call.Path); !ok {
					t.Errorf("%s calls %s %s %s, which that service does not serve",
						name, call.Service, call.Method, call.Path)
				}
			}
		}
	}
}

func TestTopology_ProbabilitiesAreValid(t *testing.T) {
	for name, role := range roles {
		for _, endpoint := range role.Endpoints {
			for _, call := range endpoint.Calls {
				if call.Probability <= 0 || call.Probability > 1 {
					t.Errorf("%s -> %s has probability %v, want (0,1]",
						name, call.Service, call.Probability)
				}
			}
		}
	}
}

func TestTopology_HasNoCycles(t *testing.T) {
	// A cycle would make the demo recurse until it exhausts its request budget.
	var visit func(service string, path []string) error
	seen := map[string]bool{}

	visit = func(service string, path []string) error {
		for _, ancestor := range path {
			if ancestor == service {
				t.Errorf("cycle in the topology: %v -> %s", path, service)
				return nil
			}
		}
		if seen[service] {
			return nil
		}
		role := roles[service]
		for _, endpoint := range role.Endpoints {
			for _, call := range endpoint.Calls {
				_ = visit(call.Service, append(path, service))
			}
		}
		seen[service] = true
		return nil
	}

	for name := range roles {
		_ = visit(name, nil)
	}
}

func TestTopology_EveryRoleServesSomething(t *testing.T) {
	for name, role := range roles {
		if len(role.Endpoints) == 0 {
			t.Errorf("role %q serves no endpoints", name)
		}
		if role.Version == "" {
			t.Errorf("role %q has no version; deploy scenarios need one to change", name)
		}
	}
}

func TestRoleByName_UnknownRoleIsAnError(t *testing.T) {
	if _, err := roleByName("nope"); err == nil {
		t.Error("roleByName accepted an unknown role")
	}
}

func TestTopology_QueryArgsMatchPlaceholders(t *testing.T) {
	// pgx rejects a call whose argument count differs from the statement's
	// placeholder count with "expected N arguments, got M". That failure only
	// appears at runtime, on one endpoint, as a 100% error rate — which is
	// exactly how it was found. This test moves the detection to build time.
	for name, role := range roles {
		for _, endpoint := range role.Endpoints {
			for _, q := range endpoint.Queries {
				want := highestPlaceholder(q.Statement)
				if got := len(q.Args); got != want {
					t.Errorf("%s %s %s: statement uses %d placeholders but declares %d arguments\n  %s",
						name, q.Operation, q.Table, want, got, q.Statement)
				}
			}
		}
	}
}

func TestTopology_QueryArgGeneratorsAreKnown(t *testing.T) {
	for name, role := range roles {
		for _, endpoint := range role.Endpoints {
			for _, q := range endpoint.Queries {
				if _, err := queryArgs(q); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
		}
	}
}

// highestPlaceholder returns the largest N in the $N placeholders of a
// statement, which is the number of arguments pgx expects.
func highestPlaceholder(statement string) int {
	highest := 0
	for i := 0; i < len(statement); i++ {
		if statement[i] != '$' {
			continue
		}
		n := 0
		j := i + 1
		for ; j < len(statement) && statement[j] >= '0' && statement[j] <= '9'; j++ {
			n = n*10 + int(statement[j]-'0')
		}
		if j > i+1 && n > highest {
			highest = n
		}
		i = j - 1
	}
	return highest
}
