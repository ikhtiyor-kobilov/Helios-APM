package auth

import (
	"strings"
	"time"
	"unicode"
)

// Teams are what makes ScopeModeTeams usable.
//
// Phase 10 enforced the scope — a user in "teams" mode sees the union of their
// teams' services — but gave nobody a way to create a team or put a service in
// one, so the mode could only ever resolve to nothing. A team here is a pure
// visibility grouping: it grants no permissions of its own, because a role
// already says what someone may do and mixing the two produces a system where
// nobody can answer "why can they see this".

// ServiceRef names one service in one environment. The pair is the identity
// the span store and the registry both use; a name alone would let a staging
// deployment be granted by accident along with production.
type ServiceRef struct {
	Name        string `json:"name"`
	Environment string `json:"environment"`
}

// DefaultEnvironment is what a reference without one means. It matches the
// service_registry column default, so a row written by either side agrees.
const DefaultEnvironment = "production"

// Normalized fills in the environment and trims the name.
func (r ServiceRef) Normalized() ServiceRef {
	r.Name = strings.TrimSpace(r.Name)
	if r.Environment = strings.TrimSpace(r.Environment); r.Environment == "" {
		r.Environment = DefaultEnvironment
	}
	return r
}

// TeamMember is a user's membership, carrying enough of the account to render
// a list without a second query per row.
type TeamMember struct {
	UserID      int64     `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	JoinedAt    time.Time `json:"joined_at"`
}

// Team is a group of people and the services they may see.
type Team struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Slug        string       `json:"slug"`
	Description string       `json:"description"`
	CreatedAt   time.Time    `json:"created_at"`
	Members     []TeamMember `json:"members"`
	Services    []ServiceRef `json:"services"`
}

// TeamPatch is a partial update, for the same reason UserPatch is one.
type TeamPatch struct {
	Name        *string
	Description *string
}

// Slugify derives the stable identifier from a display name.
//
// The slug is what a URL and an alert template refer to, so it is generated
// once at creation and never rewritten when the name is edited: a team that
// renames itself must not break the links pointing at it.
func Slugify(name string) string {
	var b strings.Builder
	lastDash := true // leading dashes are dropped by starting as though one was written
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
