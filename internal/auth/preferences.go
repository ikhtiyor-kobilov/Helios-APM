package auth

import (
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
)

// Preferences is how one person likes the console, kept on their account so it
// follows them to another browser. Every field is optional, and empty means the
// console's own default. They are read by the console and by nothing else: none of
// them decides what anybody may see.
type Preferences struct {
	Language string `json:"language,omitempty"`
	Theme    string `json:"theme,omitempty"`
	// TimeRange and Refresh are the time picker's ids.
	TimeRange string `json:"time_range,omitempty"`
	Refresh   string `json:"refresh,omitempty"`
	// Environment is what the console opens on instead of every environment.
	Environment string `json:"environment,omitempty"`
	// HomeApplication is what the console opens on instead of the list.
	HomeApplication string `json:"home_application,omitempty"`
	Density         string `json:"density,omitempty"`
	// Watchlist is the services this person starred. The home page lists them
	// first and the wall display shows only them, so it lives on the account
	// rather than in one browser: the TV in the office and the laptop at home
	// watch the same things.
	Watchlist []string `json:"watchlist,omitempty"`
	// Motion "reduce" stills the console's animations on this account even
	// where the operating system does not ask for it: the shader backdrops cost
	// a slow machine more than they give it.
	Motion string `json:"motion,omitempty"`
	// ChartTables "show" puts the "Table" button under every chart. It is off
	// unless asked for: most readers want the plot, and a row of buttons under
	// every panel is clutter to them. The table itself stays for screen readers.
	ChartTables string `json:"chart_tables,omitempty"`
	// HourCycle and TimeZone say how a time is written. TimeZone is empty or
	// "local" for the browser's own zone, "utc", or an IANA name such as
	// Asia/Tashkent: a browser on a server or a VM often sits in UTC while the
	// person reading it does not, and the console writes times in this zone.
	HourCycle string `json:"hour_cycle,omitempty"`
	TimeZone  string `json:"time_zone,omitempty"`
	// NotifyMinSeverity is the least severe incident that still pops up on the
	// desktop; QuietFrom and QuietTo ("HH:MM", the viewer's zone) are the hours
	// nothing does. Both are this person's, so they live on the account; whether
	// a browser may notify at all stays that browser's own choice.
	NotifyMinSeverity string `json:"notify_min_severity,omitempty"`
	QuietFrom         string `json:"quiet_from,omitempty"`
	QuietTo           string `json:"quiet_to,omitempty"`
	// SavedSearches are filters this person named on the logs and traces
	// pages: the page and its query string, without an absolute window, so
	// "checkout errors" opens on the last hour whenever it is opened.
	SavedSearches []SavedSearch `json:"saved_searches,omitempty"`
}

// SavedSearch is one named filter.
type SavedSearch struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Query string `json:"query"`
}

// MaxSavedSearches bounds the list: past a few dozen it is a second search.
const MaxSavedSearches = 30

// savedSearchPages are the pages a saved search may open. A fixed list, so a
// preference can never become a link somewhere else.
var savedSearchPages = []string{"/logs", "/traces"}

// MaxWatchlist bounds the starred services. A watchlist of hundreds is the
// service list again, and every entry is a sparkline query on the home page.
const MaxWatchlist = 50

const maxPreferenceLength = 128

// Validate refuses a value the console could not use. The free-text fields end up
// in a URL's query string, so they are held to what an id can look like.
func (p Preferences) Validate() error {
	for _, check := range []struct {
		name, value string
		allowed     []string
	}{
		{"language", p.Language, []string{"en", "uz", "ru"}},
		{"theme", p.Theme, []string{"auto", "day", "night"}},
		{"density", p.Density, []string{"comfortable", "compact"}},
		{"motion", p.Motion, []string{"full", "reduce"}},
		{"chart_tables", p.ChartTables, []string{"show", "hide"}},
		{"hour_cycle", p.HourCycle, []string{"h12", "h23"}},
		{"notify_min_severity", p.NotifyMinSeverity, []string{"info", "low", "medium", "warning", "high", "critical"}},
	} {
		if check.value != "" && !slices.Contains(check.allowed, check.value) {
			return fmt.Errorf("%s must be one of %s", check.name, strings.Join(check.allowed, ", "))
		}
	}
	if !knownZone(p.TimeZone) {
		return fmt.Errorf("time_zone must be local, utc or an IANA zone such as Asia/Tashkent")
	}
	for _, field := range []struct{ name, value string }{
		{"time_range", p.TimeRange},
		{"refresh", p.Refresh},
		{"environment", p.Environment},
		{"home_application", p.HomeApplication},
	} {
		if err := idLike(field.name, field.value); err != nil {
			return err
		}
	}
	// Quiet hours are a pair: one end alone is not a stretch of time.
	if (p.QuietFrom == "") != (p.QuietTo == "") {
		return fmt.Errorf("quiet_from and quiet_to go together")
	}
	for _, field := range []struct{ name, value string }{{"quiet_from", p.QuietFrom}, {"quiet_to", p.QuietTo}} {
		if field.value != "" && !clockTime(field.value) {
			return fmt.Errorf("%s must be a time as HH:MM", field.name)
		}
	}
	if len(p.Watchlist) > MaxWatchlist {
		return fmt.Errorf("watchlist holds at most %d services", MaxWatchlist)
	}
	for _, name := range p.Watchlist {
		if name == "" {
			return fmt.Errorf("watchlist has an empty name")
		}
		if err := idLike("watchlist", name); err != nil {
			return err
		}
	}
	if len(p.SavedSearches) > MaxSavedSearches {
		return fmt.Errorf("saved_searches holds at most %d searches", MaxSavedSearches)
	}
	for _, search := range p.SavedSearches {
		if err := search.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (s SavedSearch) validate() error {
	name := strings.TrimSpace(s.Name)
	if name == "" || len(name) > 80 {
		return fmt.Errorf("a saved search needs a name of at most 80 characters")
	}
	if !slices.Contains(savedSearchPages, s.Path) {
		return fmt.Errorf("a saved search opens %s", strings.Join(savedSearchPages, " or "))
	}
	if len(s.Query) > 1024 || strings.HasPrefix(s.Query, "?") {
		return fmt.Errorf("a saved search's query is at most 1024 characters, without the ?")
	}
	for _, r := range s.Name + s.Query {
		if unicode.IsControl(r) {
			return fmt.Errorf("a saved search has a character it cannot have")
		}
	}
	return nil
}

// idLike holds a value that ends up in a URL to what an id can look like.
func idLike(name, value string) error {
	if len(value) > maxPreferenceLength {
		return fmt.Errorf("%s is too long", name)
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_. :/", r) {
			return fmt.Errorf("%s has a character it cannot have", name)
		}
	}
	return nil
}

// clockTime is "HH:MM" on a 24-hour clock.
func clockTime(value string) bool {
	if len(value) != 5 || value[2] != ':' {
		return false
	}
	h, m := value[:2], value[3:]
	for _, r := range h + m {
		if r < '0' || r > '9' {
			return false
		}
	}
	return (h[0] < '2' || (h[0] == '2' && h[1] <= '3')) && m[0] <= '5'
}

// knownZone accepts what the console can hand Intl as a timeZone. The zone
// database is embedded (time/tzdata) because the runtime image carries none,
// and "Local" is refused: it would name the server's zone, not the reader's.
func knownZone(zone string) bool {
	switch zone {
	case "", "local", "utc":
		return true
	case "Local":
		return false
	}
	if len(zone) > 64 || strings.Contains(zone, "..") {
		return false
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}
