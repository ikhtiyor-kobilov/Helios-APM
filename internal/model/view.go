package model

import (
	"fmt"
	"strings"
	"time"
)

// SavedView is a named filter set on one page, belonging to one person.
//
// The filters are kept as the page's own query string rather than as named
// fields. Every page filters by something different — a log level here, a
// status class and a service there — and a typed struct would have to grow a
// field, a migration and a version negotiation each time a page gained a
// control. The console already treats the query string as the question it is
// asking, so a saved view is that question written down.
type SavedView struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"-"`
	Name   string `json:"name"`
	// Route is the path the view belongs to, such as "/logs". A view is
	// offered only on the page it was saved from.
	Route string `json:"route"`
	// Query is the query string without its leading "?".
	Query     string    `json:"query"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// maxViewQuery bounds the stored query string. Every console filter together
// is a few hundred bytes; four kilobytes is room to spare and small enough
// that a crafted URL cannot be used to store a document.
const maxViewQuery = 4096

const maxViewName = 80

// Validate checks a view before it is stored.
func (v SavedView) Validate() error {
	if v.UserID <= 0 {
		return fmt.Errorf("%w: a saved view belongs to somebody", ErrInvalid)
	}
	if strings.TrimSpace(v.Name) == "" {
		return fmt.Errorf("%w: a saved view needs a name", ErrInvalid)
	}
	if len(v.Name) > maxViewName {
		return fmt.Errorf("%w: a name is at most %d characters", ErrInvalid, maxViewName)
	}
	// A route has to be a path on this console, not somewhere else: the
	// console navigates to it, and "https://elsewhere" in that field would
	// turn a saved view into an open redirect.
	if !strings.HasPrefix(v.Route, "/") || strings.HasPrefix(v.Route, "//") {
		return fmt.Errorf("%w: a route is a path beginning with /", ErrInvalid)
	}
	if strings.ContainsAny(v.Route, " \t\n") {
		return fmt.Errorf("%w: a route cannot contain whitespace", ErrInvalid)
	}
	if len(v.Query) > maxViewQuery {
		return fmt.Errorf("%w: the filters are too long to store", ErrInvalid)
	}
	return nil
}
