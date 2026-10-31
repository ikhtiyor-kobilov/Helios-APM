package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// The control plane's human side: what an operator knows about a service that
// telemetry cannot tell them, and the handful of settings that would otherwise
// need a restart to change.

// ServiceRegistryEntry pairs a discovered service with the facts a person
// knows about it.
//
// Discovery writes the name, the environment and the timestamps; a human
// writes the rest. The two halves are one row rather than two tables because
// the question they answer together — "who do I call about checkout" — is
// asked in one breath during an incident.
type ServiceRegistryEntry struct {
	ID            int64     `json:"id"`
	Service       string    `json:"service"`
	Environment   string    `json:"environment"`
	DisplayName   string    `json:"display_name"`
	Team          string    `json:"team"`
	Tier          int       `json:"tier"`
	RepositoryURL string    `json:"repository_url"`
	RunbookURL    string    `json:"runbook_url"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	// RetiredAt is when somebody took this service out of the console. Nil is
	// the normal case, and a pointer rather than a zero time because "never
	// retired" and "retired at the zero hour" are different answers and JSON
	// renders the second as a real date.
	//
	// A retired row keeps everything else it had, including a last_seen_at that
	// carries on moving if the service is still sending. That pairing — retired
	// but still talking — is the one the console has to show rather than hide.
	RetiredAt *time.Time `json:"retired_at,omitempty"`

	// Namespace is the service.namespace telemetry last reported, and
	// Application an operator's override of it. The application a service is
	// filed under is the override where there is one — see AppName.
	Namespace   string `json:"namespace"`
	Application string `json:"application"`
}

// AppName is the application this service belongs to: the operator's word if
// they gave one, what telemetry said otherwise, and empty when neither did.
func (e ServiceRegistryEntry) AppName() string {
	if e.Application != "" {
		return e.Application
	}
	return e.Namespace
}

// maxApplicationName bounds a name typed into a form. Long enough for any real
// product name, short enough that a card can print it.
const maxApplicationName = 64

// ValidateApplicationName refuses a name the console could not route to or
// print. Empty is allowed: it clears the override.
func ValidateApplicationName(name string) error {
	if len(name) > maxApplicationName {
		return fmt.Errorf("%w: an application name is at most %d characters", ErrInvalid, maxApplicationName)
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("%w: an application name has no leading or trailing spaces", ErrInvalid)
	}
	for _, r := range name {
		if r == '/' || unicode.IsControl(r) {
			return fmt.Errorf("%w: an application name has no slashes or control characters", ErrInvalid)
		}
	}
	return nil
}

// RegistryPatch edits the human half. Nil fields are left alone, so a form that
// only sets a runbook does not blank an owner somebody else filled in.
type RegistryPatch struct {
	DisplayName   *string
	Team          *string
	Tier          *int
	RepositoryURL *string
	RunbookURL    *string
	Application   *string
}

// TierUnset is the tier a row gets before anyone has classified it. Tiers run
// 0 (the instance stops without it) to 5 (nobody is paged), matching the
// service_registry CHECK constraint.
const TierUnset = 3

// InstanceSettings is what an operator can change without a redeploy.
//
// Everything else stays in the environment: a setting that lives in two places
// has two answers, and the one in the database is the one nobody greps for.
// What is here earned its place by being either shown to a human (the instance
// name), handed to a stranger (the ingest endpoints), or expensive to get wrong
// in a restart loop (retention).
type InstanceSettings struct {
	InstanceName string `json:"instance_name"`
	// OTLPHTTPEndpoint and OTLPGRPCEndpoint are what quick setup writes into a
	// snippet. They are settings rather than derived from the listen address
	// because the address HELIOS binds is almost never the address a service on
	// another host reaches it by.
	OTLPHTTPEndpoint string `json:"otlp_http_endpoint"`
	OTLPGRPCEndpoint string `json:"otlp_grpc_endpoint"`
	// ConsoleURL is the address a notification links back to. Like the OTLP
	// endpoints it is a setting rather than something derived from the listen
	// address: the console is reached through whatever proxy or tunnel the
	// operator put in front of it, and a link to 0.0.0.0:8081 helps nobody.
	ConsoleURL string `json:"console_url"`
	// NotificationLanguage is what an alert on Telegram, Slack or email is
	// written in: en, uz or ru. One for the instance, because a channel's
	// readers are a team and the team already chose. The console still
	// follows each reader's own choice.
	NotificationLanguage string `json:"notification_language"`
	// DefaultEnvironment is what a service that does not set
	// deployment.environment is filed under.
	DefaultEnvironment string          `json:"default_environment"`
	Retention          RetentionPolicy `json:"retention"`
	// DataCollectors are the span attributes an operator called business data
	// (user.id, tenant, order.total): a classic APM's data collectors. Every
	// attribute is stored anyway; these are the ones each request in a list
	// carries beside its timing, and the ones worth searching by.
	DataCollectors []string `json:"data_collectors"`
}

// MaxDataCollectors bounds the list. Each is a column on every request row,
// and a table thirty columns wide is read by nobody.
const MaxDataCollectors = 20

var dataCollectorKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.\-/]{0,127}$`)

// NormalizeDataCollectors trims, drops blanks and repeats, and refuses a key
// no instrumentation could have set — a typo saved here would be a column that
// is empty forever with nothing to say why.
func NormalizeDataCollectors(keys []string) ([]string, error) {
	out := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		if !dataCollectorKey.MatchString(k) {
			return nil, fmt.Errorf("%q is not an attribute key", k)
		}
		seen[k] = true
		out = append(out, k)
	}
	if len(out) > MaxDataCollectors {
		return nil, fmt.Errorf("%d data collectors; at most %d", len(out), MaxDataCollectors)
	}
	return out, nil
}

// RetentionPolicy is how long each shape of telemetry is kept.
//
// Raw and rollup are separate knobs because they cost differently: raw spans
// are the bulk of the disk, and the per-minute rollups that draw every chart
// are small enough to keep for months.
//
// Phase 18 added the tier. The two numbers above stay the instance-wide
// default; Pillars overrides them per signal, because a day of spans and a day
// of metric points differ by an order of magnitude in cost and by rather more
// than that in how long they stay useful. One number for all four means the
// cheapest pillar is thrown away as early as the most expensive.
type RetentionPolicy struct {
	RawDays    int              `json:"raw_days"`
	RollupDays int              `json:"rollup_days"`
	Pillars    PillarRetentions `json:"pillars"`
}

// PillarRetention is one signal's tier: how long the raw rows live, and how
// long the aggregate that outlives them does.
//
// Zero means "use the instance-wide default". That is what keeps an existing
// settings row behaving exactly as it did before this field existed — a
// migration that had to backfill four pairs of numbers would be a migration
// that could get one of them wrong.
type PillarRetention struct {
	// HotDays is how long the raw rows are kept — spans, log lines, profiles.
	HotDays int `json:"hot_days"`
	// AggregatedDays is how long the per-minute rollup is kept after that.
	// HELIOS already writes those rollups through materialized views, so the
	// tier is two TTLs rather than a `TTL … GROUP BY` re-aggregating rows that
	// are already aggregated.
	AggregatedDays int `json:"aggregated_days"`
}

// PillarRetentions is the per-signal overrides. A struct rather than a map so
// the whole policy stays comparable: the settings handler applies an ALTER only
// when the policy actually changed, and that check is an equality test.
type PillarRetentions struct {
	Traces   PillarRetention `json:"traces"`
	Logs     PillarRetention `json:"logs"`
	Metrics  PillarRetention `json:"metrics"`
	Profiles PillarRetention `json:"profiles"`
}

// Pillar names one signal, for the retention tier and for the messages that
// report it.
type Pillar string

const (
	PillarTraces   Pillar = "traces"
	PillarLogs     Pillar = "logs"
	PillarMetrics  Pillar = "metrics"
	PillarProfiles Pillar = "profiles"
)

// Pillars lists them in a stable order, so a report and a test agree.
func Pillars() []Pillar { return []Pillar{PillarTraces, PillarLogs, PillarMetrics, PillarProfiles} }

// Override returns the raw override stored for one pillar, zeros and all.
func (p RetentionPolicy) Override(pillar Pillar) PillarRetention {
	switch pillar {
	case PillarTraces:
		return p.Pillars.Traces
	case PillarLogs:
		return p.Pillars.Logs
	case PillarMetrics:
		return p.Pillars.Metrics
	case PillarProfiles:
		return p.Pillars.Profiles
	}
	return PillarRetention{}
}

// For resolves one pillar's tier, filling each unset half from the
// instance-wide default.
//
// The two halves fall back separately: an operator who only wants spans kept
// for two days should not have to restate the rollup window to say so.
func (p RetentionPolicy) For(pillar Pillar) PillarRetention {
	tier := p.Override(pillar)
	if tier.HotDays <= 0 {
		tier.HotDays = p.RawDays
	}
	if tier.AggregatedDays <= 0 {
		tier.AggregatedDays = p.RollupDays
	}
	return tier
}

// DefaultSettings is what an instance that has never been configured reports.
// The retention numbers match the TTLs the ClickHouse migrations create, so
// reading the settings before anyone has written them does not describe an
// instance that does not exist.
func DefaultSettings() InstanceSettings {
	return InstanceSettings{
		InstanceName:         "HELIOS",
		NotificationLanguage: "en",
		DefaultEnvironment:   "production",
		Retention:            RetentionPolicy{RawDays: 7, RollupDays: 30},
	}
}
