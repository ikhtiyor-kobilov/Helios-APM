package auth

import (
	"fmt"
	"slices"
	"strings"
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
}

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
	} {
		if check.value != "" && !slices.Contains(check.allowed, check.value) {
			return fmt.Errorf("%s must be one of %s", check.name, strings.Join(check.allowed, ", "))
		}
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
