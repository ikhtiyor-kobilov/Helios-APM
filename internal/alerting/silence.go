package alerting

import (
	"strings"
	"time"
)

// Silences and maintenance windows.
//
// They are one mechanism with two shapes because they are one idea: "do not
// tell anybody about this, for this reason, until this time". Separating them
// would mean two matchers, two editors and two places to look when an alert
// that should have fired did not.

// Recurrence is how a silence repeats.
type Recurrence string

const (
	// RecurrenceNone is a one-off: an incident being worked on, a service
	// known to be broken until Monday.
	RecurrenceNone Recurrence = "none"
	// RecurrenceWeekly is a maintenance window: the nightly batch that always
	// spikes latency, the Sunday reindex.
	RecurrenceWeekly Recurrence = "weekly"
)

// Silence suppresses notification for anything its matchers cover.
//
// The json names are the console's (lib/api/alerting.ts Silence): the API
// writes this struct as it is, and untagged it read ID, Reason, EndsAt.
type Silence struct {
	ID          int64    `json:"id"`
	Reason      string   `json:"reason"`
	Author      string   `json:"author"`
	Service     string   `json:"service,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Operation   string   `json:"operation,omitempty"`
	RuleID      int64    `json:"rule_id,omitempty"`
	Severity    Severity `json:"severity,omitempty"`

	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`

	Recurrence Recurrence `json:"recurrence"`
	// Weekdays and the daily window apply to a weekly recurrence. The window
	// is wall-clock in TimeZone (an IANA name), or the instance's own zone
	// when that is empty, because that is how a maintenance window is agreed
	// by the people who keep it — and the API's container usually sits in UTC
	// while they do not.
	Weekdays   []time.Weekday `json:"weekdays,omitempty"`
	DailyStart string         `json:"daily_start,omitempty"` // "02:00"
	DailyEnd   string         `json:"daily_end,omitempty"`   // "03:30"
	TimeZone   string         `json:"time_zone,omitempty"`

	// Maintenance says the outage is planned: while the window is in force a
	// rule it covers is not evaluated at all, so no incident opens, rather
	// than opening one and only keeping quiet about it. A service stopped on
	// purpose is not an outage with a postmortem to write.
	Maintenance bool `json:"maintenance"`
}

// Active reports whether this silence is in force now.
func (s Silence) Active(now time.Time) bool {
	if !s.StartsAt.IsZero() && now.Before(s.StartsAt) {
		return false
	}
	if !s.EndsAt.IsZero() && !now.Before(s.EndsAt) {
		return false
	}
	if s.Recurrence != RecurrenceWeekly {
		return true
	}
	if s.TimeZone != "" {
		// Checked when the silence was made; one that stopped loading reads
		// in the instance's zone rather than silencing nothing.
		if zone, err := time.LoadLocation(s.TimeZone); err == nil {
			now = now.In(zone)
		}
	}

	if len(s.Weekdays) > 0 && !containsWeekday(s.Weekdays, now.Weekday()) {
		return false
	}
	start, okStart := parseClock(s.DailyStart)
	end, okEnd := parseClock(s.DailyEnd)
	if !okStart || !okEnd {
		// A recurrence with an unreadable window silences nothing. Failing
		// open is the only safe direction here: the cost is a notification
		// somebody expected to be suppressed, and the alternative is silence
		// nobody chose.
		return false
	}

	minutes := now.Hour()*60 + now.Minute()
	if start <= end {
		return minutes >= start && minutes < end
	}
	// A window that crosses midnight, such as 23:00 to 01:00.
	return minutes >= start || minutes < end
}

// Matches reports whether this silence covers an alert. An empty field matches
// everything, so a silence with no matchers at all silences the instance —
// which is occasionally what somebody wants during a migration, and is visible
// in the list because the reason and the author are shown beside it.
func (s Silence) Matches(state State, rule Rule) bool {
	if s.RuleID != 0 && s.RuleID != rule.ID {
		return false
	}
	if s.Service != "" && !strings.EqualFold(s.Service, state.Service) {
		return false
	}
	if s.Environment != "" && !strings.EqualFold(s.Environment, state.Environment) {
		return false
	}
	if s.Operation != "" && !strings.EqualFold(s.Operation, state.Operation) {
		return false
	}
	if s.Severity != "" && s.Severity != rule.Severity {
		return false
	}
	return true
}

// FirstSilencing returns the silence that suppresses this alert, if any. The
// first one is returned rather than a list because the notification says why it
// was suppressed, and one reason is an explanation while five are a shrug.
func FirstSilencing(silences []Silence, state State, rule Rule, now time.Time) (Silence, bool) {
	for _, silence := range silences {
		if silence.Active(now) && silence.Matches(state, rule) {
			return silence, true
		}
	}
	return Silence{}, false
}

// InMaintenance reports whether a maintenance window covers this series now.
func InMaintenance(silences []Silence, state State, rule Rule, now time.Time) bool {
	for _, silence := range silences {
		if silence.Maintenance && silence.Active(now) && silence.Matches(state, rule) {
			return true
		}
	}
	return false
}

func containsWeekday(days []time.Weekday, day time.Weekday) bool {
	for _, candidate := range days {
		if candidate == day {
			return true
		}
	}
	return false
}

// parseClock reads "HH:MM" into minutes past midnight.
func parseClock(raw string) (int, bool) {
	parts := strings.SplitN(strings.TrimSpace(raw), ":", 2)
	if len(parts) != 2 {
		return 0, false
	}
	hour, okHour := atoi(parts[0])
	minute, okMinute := atoi(parts[1])
	if !okHour || !okMinute || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

func atoi(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	value := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
		value = value*10 + int(r-'0')
	}
	return value, true
}
