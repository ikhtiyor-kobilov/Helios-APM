package chaos

import "testing"

func TestScenarios_AllAreValid(t *testing.T) {
	for _, s := range List() {
		t.Run(s.Name, func(t *testing.T) {
			if err := s.Validate(); err != nil {
				t.Errorf("invalid scenario: %v", err)
			}
			if s.Title == "" || s.Description == "" || s.Demonstrates == "" {
				t.Error("scenario is missing the prose the console renders")
			}
		})
	}
}

func TestScenarios_TargetKnownServices(t *testing.T) {
	// A scenario aimed at a service that does not exist would silently do
	// nothing, which is the hardest kind of demo bug to notice.
	known := map[string]bool{
		"edge-gateway": true, "checkout": true, "payment": true,
		"inventory": true, "auth": true, "notification": true,
	}
	for _, s := range List() {
		for service := range s.Profiles {
			if !known[service] {
				t.Errorf("scenario %s targets unknown service %q", s.Name, service)
			}
		}
		if s.Change != nil && !known[s.Change.Service] {
			t.Errorf("scenario %s reports a change for unknown service %q", s.Name, s.Change.Service)
		}
	}
}

func TestScenarios_DeployRegressionCarriesItsChangeEvent(t *testing.T) {
	// This is the scenario that demonstrates Change Intelligence; without the
	// change event it demonstrates nothing.
	s, ok := Get("deploy-regression")
	if !ok {
		t.Fatal("deploy-regression scenario is missing")
	}
	if s.Change == nil {
		t.Fatal("deploy-regression has no change event")
	}
	if s.Change.Version == s.Change.PreviousVersion {
		t.Error("the change event does not describe an actual version change")
	}
	if s.Profiles[s.Change.Service].Version != s.Change.Version {
		t.Error("the injected version does not match the reported deploy")
	}
}

func TestGet_UnknownScenario(t *testing.T) {
	if _, ok := Get("does-not-exist"); ok {
		t.Error("Get reported an unknown scenario as found")
	}
}

func TestList_IsSorted(t *testing.T) {
	list := List()
	for i := 1; i < len(list); i++ {
		if list[i-1].Name > list[i].Name {
			t.Fatalf("List is not sorted: %q before %q", list[i-1].Name, list[i].Name)
		}
	}
}
