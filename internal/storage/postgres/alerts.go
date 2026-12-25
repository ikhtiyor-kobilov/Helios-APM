package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/notify"
	"github.com/sirius-io/sirius/internal/secretbox"
)

// The alerting control plane: rules, the state one row per fingerprint,
// silences, the channels a rule delivers to, the delivery queue and the rota.
//
// It is one store for the same reason the identity one is: every tick of the
// evaluator reads rules, states and silences together, and splitting them would
// turn one round of queries into three.

const alertRuleColumns = `id, name, kind, service_name, deployment_env, operation,
	definition, severity, is_enabled, for_seconds,
	escalate_after_seconds, origin, created_at, updated_at,
	resolve_after_seconds, repeat_every_seconds`

const alertStateColumns = `fingerprint, alert_rule_id, service_name, deployment_env, operation,
	phase, value, summary, since, firing_since, last_evaluated_at, last_notified_at,
	acknowledged_at, acknowledged_by, escalated_at, summary_phrase, clear_since`

const silenceColumns = `id, reason, author, coalesce(author_user_id, 0), service_name,
	deployment_env, operation, coalesce(alert_rule_id, 0), severity,
	starts_at, ends_at, recurrence, weekdays, daily_start, daily_end, created_at, maintenance, time_zone`

const channelColumns = `id, name, kind, config, is_enabled, created_at`

// AlertStore implements alerting.Store and the alert half of the API.
type AlertStore struct {
	client *Client
}

func NewAlertStore(c *Client) *AlertStore { return &AlertStore{client: c} }

var (
	_ alerting.Store  = (*AlertStore)(nil)
	_ alerting.Writer = (*AlertStore)(nil)
	_ alerting.Lock   = (*AdvisoryLock)(nil)
)

// --- rules -------------------------------------------------------------------

func (s *AlertStore) EnabledRules(ctx context.Context) ([]alerting.Rule, error) {
	return s.rules(ctx, true)
}

func (s *AlertStore) Rules(ctx context.Context) ([]alerting.Rule, error) {
	return s.rules(ctx, false)
}

func (s *AlertStore) rules(ctx context.Context, onlyEnabled bool) ([]alerting.Rule, error) {
	// slo_burn rows predate the removal of objectives. They stay stored, and
	// nothing reads them: migration 030 switched them off.
	where := " WHERE kind <> 'slo_burn'"
	if onlyEnabled {
		where += " AND is_enabled"
	}
	rows, err := s.client.Pool.Query(ctx, "SELECT "+alertRuleColumns+" FROM alert_rules"+where+" ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list alert rules: %w", err)
	}
	defer rows.Close()

	rules := make([]alerting.Rule, 0, 16)
	byID := make(map[int64]int, 16)
	for rows.Next() {
		rule, err := scanAlertRule(rows)
		if err != nil {
			return nil, err
		}
		byID[rule.ID] = len(rules)
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return rules, nil
	}

	// The channel bindings in one more query rather than one per rule: a tick
	// that issues a query per rule is a tick that gets slower as the instance
	// gets more useful.
	channelRows, err := s.client.Pool.Query(ctx,
		"SELECT alert_rule_id, channel_id, is_escalation FROM alert_rule_channels")
	if err != nil {
		return nil, fmt.Errorf("list rule channels: %w", err)
	}
	defer channelRows.Close()
	for channelRows.Next() {
		var (
			ruleID, channelID int64
			escalation        bool
		)
		if err := channelRows.Scan(&ruleID, &channelID, &escalation); err != nil {
			return nil, fmt.Errorf("scan rule channel: %w", err)
		}
		index, ok := byID[ruleID]
		if !ok {
			continue
		}
		if escalation {
			rules[index].EscalationChannelIDs = append(rules[index].EscalationChannelIDs, channelID)
			continue
		}
		rules[index].ChannelIDs = append(rules[index].ChannelIDs, channelID)
	}
	return rules, channelRows.Err()
}

func (s *AlertStore) Rule(ctx context.Context, id int64) (alerting.Rule, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+alertRuleColumns+" FROM alert_rules WHERE id = $1", id)
	return scanAlertRule(row)
}

// SaveRule inserts or updates, and rewrites the channel bindings in the same
// transaction: a rule saved with channels that did not take is a rule that
// fires into nothing.
func (s *AlertStore) SaveRule(ctx context.Context, rule alerting.Rule) (alerting.Rule, error) {
	definition, err := json.Marshal(rule.Definition)
	if err != nil {
		return alerting.Rule{}, fmt.Errorf("encode rule definition: %w", err)
	}

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return alerting.Rule{}, fmt.Errorf("begin save rule: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var row pgx.Row
	if rule.ID > 0 {
		row = tx.QueryRow(ctx, `
UPDATE alert_rules SET
	name = $2, kind = $3, service_name = $4, deployment_env = $5, operation = $6,
	definition = $7, severity = $8, is_enabled = $9, for_seconds = $10,
	escalate_after_seconds = $11, resolve_after_seconds = $12, repeat_every_seconds = $13,
	updated_at = now()
WHERE id = $1
RETURNING `+alertRuleColumns,
			rule.ID, rule.Name, string(rule.Kind), rule.Service, rule.Environment, rule.Operation,
			definition, string(rule.Severity), rule.Enabled,
			int(rule.For.Seconds()), int(rule.EscalateAfter.Seconds()),
			int(rule.ResolveAfter.Seconds()), int(rule.RepeatEvery.Seconds()))
	} else {
		row = tx.QueryRow(ctx, `
INSERT INTO alert_rules (name, kind, service_name, deployment_env, operation,
	definition, severity, is_enabled, for_seconds, escalate_after_seconds, origin,
	resolve_after_seconds, repeat_every_seconds)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING `+alertRuleColumns,
			rule.Name, string(rule.Kind), rule.Service, rule.Environment, rule.Operation,
			definition, string(rule.Severity), rule.Enabled,
			int(rule.For.Seconds()), int(rule.EscalateAfter.Seconds()),
			originOrManual(string(rule.Origin)),
			int(rule.ResolveAfter.Seconds()), int(rule.RepeatEvery.Seconds()))
	}

	saved, err := scanAlertRule(row)
	if err != nil {
		return alerting.Rule{}, err
	}

	if _, err := tx.Exec(ctx, "DELETE FROM alert_rule_channels WHERE alert_rule_id = $1", saved.ID); err != nil {
		return alerting.Rule{}, fmt.Errorf("clear rule channels: %w", err)
	}
	for _, binding := range []struct {
		ids        []int64
		escalation bool
	}{{rule.ChannelIDs, false}, {rule.EscalationChannelIDs, true}} {
		for _, channelID := range binding.ids {
			if _, err := tx.Exec(ctx, `
INSERT INTO alert_rule_channels (alert_rule_id, channel_id, is_escalation)
VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, saved.ID, channelID, binding.escalation); err != nil {
				return alerting.Rule{}, fmt.Errorf("bind channel %d: %w", channelID, err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return alerting.Rule{}, fmt.Errorf("commit save rule: %w", err)
	}

	saved.ChannelIDs, saved.EscalationChannelIDs = rule.ChannelIDs, rule.EscalationChannelIDs
	return saved, nil
}

func (s *AlertStore) DeleteRule(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM alert_rules WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete alert rule %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// --- state -------------------------------------------------------------------

func (s *AlertStore) AlertStates(ctx context.Context) (map[string]alerting.State, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+alertStateColumns+" FROM alert_state")
	if err != nil {
		return nil, fmt.Errorf("list alert state: %w", err)
	}
	defer rows.Close()

	states := make(map[string]alerting.State, 32)
	for rows.Next() {
		state, err := scanAlertState(rows)
		if err != nil {
			return nil, err
		}
		states[state.Fingerprint] = state
	}
	return states, rows.Err()
}

// SaveAlertState upserts one row. The RCA snapshot is written only when one was
// taken — an empty argument leaves whatever the alert already froze, so a later
// evaluation does not blank the evidence it fired with.
func (s *AlertStore) SaveAlertState(ctx context.Context, state alerting.State, rcaSnapshot []byte) error {
	snapshot := "{}"
	if len(rcaSnapshot) > 0 {
		snapshot = string(rcaSnapshot)
	}

	_, err := s.client.Pool.Exec(ctx, `
INSERT INTO alert_state (fingerprint, alert_rule_id, service_name, deployment_env, operation,
	phase, value, summary, since, firing_since, last_evaluated_at, last_notified_at,
	acknowledged_at, acknowledged_by, escalated_at, rca_snapshot, summary_phrase, clear_since)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
ON CONFLICT (fingerprint) DO UPDATE SET
	phase = excluded.phase, value = excluded.value, summary = excluded.summary,
	summary_phrase = excluded.summary_phrase,
	since = excluded.since, firing_since = excluded.firing_since,
	last_evaluated_at = excluded.last_evaluated_at,
	last_notified_at = excluded.last_notified_at,
	acknowledged_at = excluded.acknowledged_at, acknowledged_by = excluded.acknowledged_by,
	escalated_at = excluded.escalated_at, clear_since = excluded.clear_since,
	rca_snapshot = CASE WHEN excluded.rca_snapshot::text = '{}'
		THEN alert_state.rca_snapshot ELSE excluded.rca_snapshot END`,
		state.Fingerprint, state.RuleID, state.Service, state.Environment, state.Operation,
		string(state.Phase), state.Value, state.Summary, state.Since, state.FiringSince,
		state.LastEvaluatedAt, state.LastNotifiedAt, state.AcknowledgedAt, state.AcknowledgedBy,
		state.EscalatedAt, snapshot, state.SummaryPhrase, state.ClearSince)
	if err != nil {
		return fmt.Errorf("save alert state %s: %w", state.Fingerprint, err)
	}
	return nil
}

// AcknowledgeAlert records who took it, and refuses to overwrite an existing
// acknowledgement: the first responder is the one who owns it.
func (s *AlertStore) AcknowledgeAlert(ctx context.Context, fingerprint, by string, at time.Time) (alerting.State, error) {
	row := s.client.Pool.QueryRow(ctx, `
UPDATE alert_state SET acknowledged_at = coalesce(acknowledged_at, $2),
	acknowledged_by = CASE WHEN acknowledged_by = '' THEN $3 ELSE acknowledged_by END
WHERE fingerprint = $1
RETURNING `+alertStateColumns, fingerprint, at, by)
	return scanAlertState(row)
}

// AlertSnapshot returns the frozen RCA for one alert.
func (s *AlertStore) AlertSnapshot(ctx context.Context, fingerprint string) ([]byte, error) {
	var raw []byte
	err := s.client.Pool.QueryRow(ctx,
		"SELECT rca_snapshot FROM alert_state WHERE fingerprint = $1", fingerprint).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	return raw, err
}

// --- silences ----------------------------------------------------------------

func (s *AlertStore) ActiveSilences(ctx context.Context, at time.Time) ([]alerting.Silence, error) {
	// The window is filtered in SQL and the recurrence in Go: a weekly window
	// is wall-clock reasoning, and expressing it in SQL would put the same rule
	// in two places.
	rows, err := s.client.Pool.Query(ctx,
		"SELECT "+silenceColumns+" FROM silences WHERE ends_at > $1 AND starts_at <= $1 ORDER BY id", at)
	if err != nil {
		return nil, fmt.Errorf("list active silences: %w", err)
	}
	defer rows.Close()
	return scanSilences(rows)
}

func (s *AlertStore) Silences(ctx context.Context) ([]alerting.Silence, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+silenceColumns+" FROM silences ORDER BY ends_at DESC")
	if err != nil {
		return nil, fmt.Errorf("list silences: %w", err)
	}
	defer rows.Close()
	return scanSilences(rows)
}

func (s *AlertStore) CreateSilence(ctx context.Context, silence alerting.Silence, authorUserID int64) (alerting.Silence, error) {
	var author any
	if authorUserID > 0 {
		author = authorUserID
	}
	weekdays := make([]int16, 0, len(silence.Weekdays))
	for _, day := range silence.Weekdays {
		weekdays = append(weekdays, int16(day))
	}
	var ruleID any
	if silence.RuleID > 0 {
		ruleID = silence.RuleID
	}
	recurrence := silence.Recurrence
	if recurrence == "" {
		recurrence = alerting.RecurrenceNone
	}

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO silences (reason, author, author_user_id, service_name, deployment_env, operation,
	alert_rule_id, severity, starts_at, ends_at, recurrence, weekdays, daily_start, daily_end, maintenance, time_zone)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
RETURNING `+silenceColumns,
		silence.Reason, silence.Author, author, silence.Service, silence.Environment, silence.Operation,
		ruleID, string(silence.Severity), silence.StartsAt, silence.EndsAt,
		string(recurrence), weekdays, silence.DailyStart, silence.DailyEnd, silence.Maintenance, silence.TimeZone)

	return scanSilence(row)
}

func (s *AlertStore) DeleteSilence(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM silences WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete silence %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// --- channels ----------------------------------------------------------------

func (s *AlertStore) Channels(ctx context.Context) ([]notify.Channel, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+channelColumns+" FROM notification_channels ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	defer rows.Close()

	channels := make([]notify.Channel, 0, 8)
	for rows.Next() {
		channel, err := scanChannel(rows, s.client.secrets)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

func (s *AlertStore) Channel(ctx context.Context, id int64) (notify.Channel, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+channelColumns+" FROM notification_channels WHERE id = $1", id)
	return scanChannel(row, s.client.secrets)
}

func (s *AlertStore) SaveChannel(ctx context.Context, channel notify.Channel) (notify.Channel, error) {
	config, err := json.Marshal(channel.Config)
	if err != nil {
		return notify.Channel{}, fmt.Errorf("encode channel config: %w", err)
	}
	if config, err = sealConfig(s.client.secrets, config); err != nil {
		return notify.Channel{}, fmt.Errorf("seal channel config: %w", err)
	}

	var row pgx.Row
	if channel.ID > 0 {
		row = s.client.Pool.QueryRow(ctx, `
UPDATE notification_channels SET name = $2, kind = $3, config = $4, is_enabled = $5
WHERE id = $1 RETURNING `+channelColumns,
			channel.ID, channel.Name, channel.Kind, config, channel.Enabled)
	} else {
		row = s.client.Pool.QueryRow(ctx, `
INSERT INTO notification_channels (name, kind, config, is_enabled)
VALUES ($1, $2, $3, $4) RETURNING `+channelColumns,
			channel.Name, channel.Kind, config, channel.Enabled)
	}

	saved, err := scanChannel(row, s.client.secrets)
	if err != nil && isUniqueViolation(err) {
		return notify.Channel{}, model.ErrConflict
	}
	return saved, err
}

func (s *AlertStore) DeleteChannel(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM notification_channels WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete channel %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// --- deliveries ---------------------------------------------------------------

func (s *AlertStore) RecordDelivery(ctx context.Context, d notify.Delivery) error {
	var channelID any
	if d.ChannelID > 0 {
		channelID = d.ChannelID
	}
	_, err := s.client.Pool.Exec(ctx, `
INSERT INTO notification_deliveries (channel_id, fingerprint, group_key, notification,
	status, attempts, last_error, payload, delivered_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		channelID, d.Fingerprint, d.GroupKey, d.Notification, d.Status,
		d.Attempts, d.LastError, d.Payload, d.DeliveredAt)
	if err != nil {
		return fmt.Errorf("record delivery: %w", err)
	}
	return nil
}

func (s *AlertStore) Deliveries(ctx context.Context, limit int) ([]notify.Delivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.client.Pool.Query(ctx, `
SELECT id, coalesce(channel_id, 0), fingerprint, group_key, notification, status,
       attempts, last_error, payload, created_at, delivered_at
FROM notification_deliveries ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer rows.Close()

	out := make([]notify.Delivery, 0, limit)
	for rows.Next() {
		var d notify.Delivery
		if err := rows.Scan(&d.ID, &d.ChannelID, &d.Fingerprint, &d.GroupKey, &d.Notification,
			&d.Status, &d.Attempts, &d.LastError, &d.Payload, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, fmt.Errorf("scan delivery: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// --- on call ------------------------------------------------------------------

func (s *AlertStore) OnCallAt(ctx context.Context, at time.Time) ([]string, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT u.display_name
FROM oncall_shifts s
JOIN users u ON u.id = s.user_id
WHERE s.starts_at <= $1 AND s.ends_at > $1
ORDER BY u.display_name`, at)
	if err != nil {
		return nil, fmt.Errorf("on call at %s: %w", at, err)
	}
	defer rows.Close()

	names := make([]string, 0, 2)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan on-call: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// --- scanning -----------------------------------------------------------------

func scanAlertRule(row scanner) (alerting.Rule, error) {
	var (
		rule                          alerting.Rule
		kind, severity, origin        string
		definition                    []byte
		forSeconds, escalationSeconds int
		resolveSeconds, repeatSeconds int
		createdAt, updatedAt          time.Time
	)
	err := row.Scan(&rule.ID, &rule.Name, &kind, &rule.Service, &rule.Environment, &rule.Operation,
		&definition, &severity, &rule.Enabled, &forSeconds, &escalationSeconds,
		&origin, &createdAt, &updatedAt, &resolveSeconds, &repeatSeconds)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return alerting.Rule{}, model.ErrNotFound
	case err != nil:
		return alerting.Rule{}, fmt.Errorf("scan alert rule: %w", err)
	}

	rule.Kind = alerting.Kind(kind)
	rule.Severity = alerting.Severity(severity)
	rule.Origin = alerting.Origin(origin)
	rule.For = time.Duration(forSeconds) * time.Second
	rule.EscalateAfter = time.Duration(escalationSeconds) * time.Second
	rule.ResolveAfter = time.Duration(resolveSeconds) * time.Second
	rule.RepeatEvery = time.Duration(repeatSeconds) * time.Second
	if len(definition) > 0 {
		if err := json.Unmarshal(definition, &rule.Definition); err != nil {
			return alerting.Rule{}, fmt.Errorf("decode definition of rule %d: %w", rule.ID, err)
		}
	}
	return rule, nil
}

func scanAlertState(row scanner) (alerting.State, error) {
	var (
		state alerting.State
		phase string
	)
	err := row.Scan(&state.Fingerprint, &state.RuleID, &state.Service, &state.Environment,
		&state.Operation, &phase, &state.Value, &state.Summary, &state.Since, &state.FiringSince,
		&state.LastEvaluatedAt, &state.LastNotifiedAt, &state.AcknowledgedAt,
		&state.AcknowledgedBy, &state.EscalatedAt, &state.SummaryPhrase, &state.ClearSince)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return alerting.State{}, model.ErrNotFound
	case err != nil:
		return alerting.State{}, fmt.Errorf("scan alert state: %w", err)
	}
	state.Phase = alerting.Phase(phase)
	return state, nil
}

func scanSilences(rows pgx.Rows) ([]alerting.Silence, error) {
	out := make([]alerting.Silence, 0, 8)
	for rows.Next() {
		silence, err := scanSilence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, silence)
	}
	return out, rows.Err()
}

func scanSilence(row scanner) (alerting.Silence, error) {
	var (
		silence              alerting.Silence
		recurrence, severity string
		weekdays             []int16
	)
	err := row.Scan(&silence.ID, &silence.Reason, &silence.Author, new(int64), &silence.Service,
		&silence.Environment, &silence.Operation, &silence.RuleID, &severity,
		&silence.StartsAt, &silence.EndsAt, &recurrence, &weekdays,
		&silence.DailyStart, &silence.DailyEnd, new(time.Time), &silence.Maintenance, &silence.TimeZone)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return alerting.Silence{}, model.ErrNotFound
	case err != nil:
		return alerting.Silence{}, fmt.Errorf("scan silence: %w", err)
	}

	silence.Recurrence = alerting.Recurrence(recurrence)
	silence.Severity = alerting.Severity(severity)
	for _, day := range weekdays {
		silence.Weekdays = append(silence.Weekdays, time.Weekday(day))
	}
	return silence, nil
}

func scanChannel(row scanner, secrets *secretbox.Box) (notify.Channel, error) {
	var (
		channel notify.Channel
		config  []byte
	)
	err := row.Scan(&channel.ID, &channel.Name, &channel.Kind, &config,
		&channel.Enabled, &channel.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return notify.Channel{}, model.ErrNotFound
	case err != nil:
		return notify.Channel{}, fmt.Errorf("scan channel: %w", err)
	}
	if len(config) > 0 {
		config, _, err := openConfig(secrets, config)
		if err != nil {
			return notify.Channel{}, fmt.Errorf("config of channel %d: %w", channel.ID, err)
		}
		if err := json.Unmarshal(config, &channel.Config); err != nil {
			return notify.Channel{}, fmt.Errorf("decode config of channel %d: %w", channel.ID, err)
		}
	}
	return channel, nil
}

// --- the evaluator lock --------------------------------------------------------

// AdvisoryLock is how exactly one process evaluates alerts.
//
// A PostgreSQL session-level advisory lock rather than a row with a lease: the
// lock is released by the database the moment the connection drops, so a
// process that is killed does not leave alerting stopped until a lease expires.
// The cost is one connection held out of the pool for as long as this process
// is the evaluator, which is the cheapest thing in this file.
type AdvisoryLock struct {
	client *Client
	key    int64
	conn   *pgxpool.Conn
}

// EvaluatorLockKey is an arbitrary constant, distinct per purpose: two
// different locks in one database must not collide, and a key nobody chose is
// how they would.
const EvaluatorLockKey int64 = 0x48454C494F5301 // "SIRIUS" and a purpose byte

func NewAdvisoryLock(c *Client, key int64) *AdvisoryLock {
	return &AdvisoryLock{client: c, key: key}
}

// EvaluatorLock is the lock this store's alerting loop should hold. It hangs
// off the store so the caller does not have to keep a client around purely to
// build one, and cannot pick a key that collides with another lock.
func (s *AlertStore) EvaluatorLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, EvaluatorLockKey)
}

// DeployLockKey is the deploy watcher's lock: one replica judges each deploy.
const DeployLockKey int64 = 0x48454C494F5305

// DeployLock is the lock the deploy watcher should hold.
func (s *AlertStore) DeployLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, DeployLockKey)
}

// VersionLockKey is the version watcher's lock: one replica writes each
// build it finds into the change log.
const VersionLockKey int64 = 0x48454C494F5307

// VersionLock is the lock the version watcher should hold.
func (s *AlertStore) VersionLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, VersionLockKey)
}

// Acquire takes the lock, or reports that somebody else holds it. Calling it
// while already holding it verifies the connection is still alive, so a process
// that lost its connection stops evaluating instead of assuming.
func (l *AdvisoryLock) Acquire(ctx context.Context) (bool, error) {
	if l.conn != nil {
		if err := l.conn.Conn().Ping(ctx); err != nil {
			l.conn.Release()
			l.conn = nil
			return false, fmt.Errorf("evaluator lock connection lost: %w", err)
		}
		return true, nil
	}

	conn, err := l.client.Pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire connection for the evaluator lock: %w", err)
	}

	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", l.key).Scan(&locked); err != nil {
		conn.Release()
		return false, fmt.Errorf("take the evaluator lock: %w", err)
	}
	if !locked {
		// Released immediately: holding a connection to say "somebody else is
		// doing this" would cost a connection per idle replica.
		conn.Release()
		return false, nil
	}

	l.conn = conn
	return true, nil
}

// Release gives the lock up. It is called on shutdown; a crash releases it too,
// because the session ends with the connection.
func (l *AdvisoryLock) Release(ctx context.Context) error {
	if l.conn == nil {
		return nil
	}
	_, err := l.conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", l.key)
	l.conn.Release()
	l.conn = nil
	if err != nil {
		return fmt.Errorf("release the evaluator lock: %w", err)
	}
	return nil
}

// AlertState returns one alert by fingerprint.
func (s *AlertStore) AlertState(ctx context.Context, fingerprint string) (alerting.State, error) {
	row := s.client.Pool.QueryRow(ctx,
		"SELECT "+alertStateColumns+" FROM alert_state WHERE fingerprint = $1", fingerprint)
	return scanAlertState(row)
}

// Alerts lists the alerts an operator should look at: everything firing, and
// what recently resolved, newest first.
func (s *AlertStore) Alerts(ctx context.Context, includeResolved bool, limit int) ([]alerting.State, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	phases := []string{string(alerting.PhaseFiring)}
	if includeResolved {
		phases = append(phases, string(alerting.PhaseResolved), string(alerting.PhasePending))
	}

	rows, err := s.client.Pool.Query(ctx, "SELECT "+alertStateColumns+`
FROM alert_state WHERE phase = ANY($1) ORDER BY since DESC LIMIT $2`, phases, limit)
	if err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	defer rows.Close()

	states := make([]alerting.State, 0, 16)
	for rows.Next() {
		state, err := scanAlertState(rows)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

// nullableID turns the zero the API and the console use for "none" into the
// NULL the schema's foreign key requires. Writing 0 would fail the reference,
// and there is no slo_definitions row with id 0 to point at.
func nullableID(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
}
