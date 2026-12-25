package auth

import "testing"

func TestSectionOfRoute(t *testing.T) {
	cases := map[string]Section{
		"/api/v1/logs":                      SectionLogs,
		"/api/v1/logs/tail":                 SectionLogs,
		"/api/v1/logs/root-cause":           SectionRCA,
		"/api/v1/rca":                       SectionRCA,
		"/api/v1/services/{name}/explain":   SectionRCA,
		"/api/v1/traces/{id}":               SectionTraces,
		"/api/v1/analysis/heatmap":          SectionTraces,
		"/api/v1/errors/source":             SectionErrors,
		"/api/v1/databases/{name}/activity": SectionDatabases,
		"/api/v1/backends":                  SectionDatabases,
		"/api/v1/metrics/query":             SectionMetrics,
		"/api/v1/incidents/{id}/timeline":   SectionIncidents,
		"/api/v1/alert-rules/{id}":          SectionAlerts,
		"/api/v1/synthetic-checks/{id}/run": SectionAlerts,
		"/api/v1/topology":                  SectionMap,
		"/api/v1/transactions/series":       SectionTransactions,
		"/api/v1/transaction-thresholds":    SectionTransactions,

		// What every page needs in order to draw at all belongs to no section.
		"/api/v1/services":               "",
		"/api/v1/services/{name}":        "",
		"/api/v1/services/{name}/health": "",
		"/api/v1/metrics/red":            "",
		"/api/v1/requests/summary":       "",
		"/api/v1/applications":           "",
		"/api/v1/auth/me":                "",
		"/api/v1/admin/users":            "",
		"/api/v1/health":                 "",
	}
	for pattern, want := range cases {
		if got := SectionOfRoute(pattern); got != want {
			t.Errorf("SectionOfRoute(%s) = %q, want %q", pattern, got, want)
		}
	}
}

func TestSectionOfRouteMatchesWholeWords(t *testing.T) {
	if got := SectionOfRoute("/api/v1/logstash"); got != "" {
		t.Fatalf("a path that only starts with a section's name got %q", got)
	}
}

func TestEverySectionHasARoute(t *testing.T) {
	covered := map[Section]bool{}
	for _, route := range sectionRoutes {
		covered[route.section] = true
	}
	for _, section := range AllSections() {
		if !covered[section] {
			t.Errorf("section %s guards no route, so denying it would only hide a link", section)
		}
	}
}

func TestCanSeeSection(t *testing.T) {
	denied := []Section{SectionLogs}
	viewer := &Principal{Kind: KindUser, Role: RoleViewer, DeniedSections: denied}
	if viewer.CanSeeSection(SectionLogs) {
		t.Error("a viewer saw a section denied to them")
	}
	if !viewer.CanSeeSection(SectionTraces) {
		t.Error("denying one section took away another")
	}
	if !viewer.CanSeeSection("") {
		t.Error("a route in no section was refused")
	}

	admin := &Principal{Kind: KindUser, Role: RoleAdmin, DeniedSections: denied}
	if !admin.CanSeeSection(SectionLogs) {
		t.Error("an operator was narrowed: they could not debug what they cannot see")
	}

	key := &Principal{Kind: KindAPIKey, Role: RoleViewer, DeniedSections: denied}
	if key.CanSeeSection(SectionLogs) {
		t.Error("a key opened a section the person who made it is refused")
	}

	var nobody *Principal
	if nobody.CanSeeSection(SectionLogs) {
		t.Error("no principal saw a section")
	}
}

func TestParseSections(t *testing.T) {
	got, err := ParseSections([]string{"logs", "traces", "logs"})
	if err != nil || len(got) != 2 {
		t.Fatalf("ParseSections = %v, %v; want the two, repeats dropped", got, err)
	}
	if _, err := ParseSections([]string{"log"}); err == nil {
		t.Fatal("a misspelt section was accepted, which would leave it open")
	}
}

func TestPreferencesValidate(t *testing.T) {
	good := Preferences{Language: "uz", Theme: "night", TimeRange: "1h", Refresh: "30s", Environment: "production", HomeApplication: "shop", Density: "compact", Watchlist: []string{"orders", "payments-api", "app.shop"},
		Motion: "reduce", ChartTables: "show", SavedSearches: []SavedSearch{{Name: "checkout errors", Path: "/logs", Query: "service=checkout&level=error&range=1h"}}, HourCycle: "h12", TimeZone: "utc", NotifyMinSeverity: "warning", QuietFrom: "22:00", QuietTo: "07:30"}
	if err := good.Validate(); err != nil {
		t.Fatalf("Validate(%+v) = %v", good, err)
	}
	for _, zone := range []string{"local", "Asia/Tashkent", "America/New_York", "UTC"} {
		if err := (Preferences{TimeZone: zone}).Validate(); err != nil {
			t.Errorf("time_zone %q was refused: %v", zone, err)
		}
	}
	if err := (Preferences{}).Validate(); err != nil {
		t.Fatalf("an empty set of preferences is what every account starts with: %v", err)
	}
	for name, bad := range map[string]Preferences{
		"language":   {Language: "de"},
		"theme":      {Theme: "dark"},
		"density":    {Density: "huge"},
		"range":      {TimeRange: "1h<script>"},
		"home":       {HomeApplication: string(make([]byte, 200))},
		"watch":      {Watchlist: []string{"orders<script>"}},
		"watchlen":   {Watchlist: make([]string, MaxWatchlist+1)},
		"watchnil":   {Watchlist: []string{""}},
		"motion":     {Motion: "slow"},
		"tables":     {ChartTables: "always"},
		"searchpath": {SavedSearches: []SavedSearch{{Name: "x", Path: "https://evil.example", Query: ""}}},
		"searchname": {SavedSearches: []SavedSearch{{Name: " ", Path: "/logs"}}},
		"searchq":    {SavedSearches: []SavedSearch{{Name: "x", Path: "/logs", Query: "?q=1"}}},
		"searchctl":  {SavedSearches: []SavedSearch{{Name: "x\n", Path: "/logs"}}},
		"searchlen":  {SavedSearches: make([]SavedSearch, MaxSavedSearches+1)},
		"hours":      {HourCycle: "h25"},
		"zone":       {TimeZone: "Mars/Olympus"},
		"zonelocal":  {TimeZone: "Local"},
		"zonepath":   {TimeZone: "../../etc/passwd"},
		"severity":   {NotifyMinSeverity: "loud"},
		"quiet":      {QuietFrom: "25:00", QuietTo: "07:00"},
		"quietfmt":   {QuietFrom: "7am", QuietTo: "08:00"},
		"quiethalf":  {QuietFrom: "22:00"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: %+v was accepted", name, bad)
		}
	}
}
