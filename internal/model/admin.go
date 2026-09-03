package model

import "time"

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
}

// RegistryPatch edits the human half. Nil fields are left alone, so a form that
// only sets a runbook does not blank an owner somebody else filled in.
type RegistryPatch struct {
	DisplayName   *string
	Team          *string
	Tier          *int
	RepositoryURL *string
	RunbookURL    *string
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
	// DefaultEnvironment is what a service that does not set
	// deployment.environment is filed under.
	DefaultEnvironment string          `json:"default_environment"`
	Retention          RetentionPolicy `json:"retention"`
}

// RetentionPolicy is how long each shape of telemetry is kept.
//
// Raw and rollup are separate knobs because they cost differently: raw spans
// are the bulk of the disk, and the per-minute rollups that draw every chart
// are small enough to keep for months.
type RetentionPolicy struct {
	RawDays    int `json:"raw_days"`
	RollupDays int `json:"rollup_days"`
}

// DefaultSettings is what an instance that has never been configured reports.
// The retention numbers match the TTLs the ClickHouse migrations create, so
// reading the settings before anyone has written them does not describe an
// instance that does not exist.
func DefaultSettings() InstanceSettings {
	return InstanceSettings{
		InstanceName:       "HELIOS",
		DefaultEnvironment: "production",
		Retention:          RetentionPolicy{RawDays: 7, RollupDays: 30},
	}
}
