package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
)

// Instance settings live in one JSONB row rather than a column per setting.
//
// The set changes with almost every phase — retention now, alert defaults in
// phase 12, sampling in phase 16 — and a migration per setting would be a
// migration per opinion. The trade is that the shape is enforced in Go instead
// of by the schema, which is why reads merge over DefaultSettings: a row
// written by an older build is missing fields, and the answer to a missing
// field is the default, not a zero.
const settingsKey = "instance"

// SettingsStore reads and writes the instance settings row.
type SettingsStore struct {
	client *Client
}

func NewSettingsStore(c *Client) *SettingsStore { return &SettingsStore{client: c} }

// Settings returns the stored settings merged over the defaults. An instance
// nobody has configured reports the defaults rather than an error: there is
// always an answer to "what is this instance called".
func (s *SettingsStore) Settings(ctx context.Context) (model.InstanceSettings, error) {
	settings := model.DefaultSettings()

	var raw []byte
	err := s.client.Pool.QueryRow(ctx,
		"SELECT value FROM settings WHERE key = $1", settingsKey).Scan(&raw)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return settings, nil
	case err != nil:
		return model.InstanceSettings{}, fmt.Errorf("read settings: %w", err)
	}

	// Unmarshalling into the pre-filled struct is the merge: a key the stored
	// document does not carry keeps the default already in the field.
	if err := json.Unmarshal(raw, &settings); err != nil {
		return model.InstanceSettings{}, fmt.Errorf("decode settings: %w", err)
	}
	return settings, nil
}

// SaveSettings replaces the row and records who did it.
func (s *SettingsStore) SaveSettings(ctx context.Context, in model.InstanceSettings, updatedBy int64) (model.InstanceSettings, error) {
	encoded, err := json.Marshal(in)
	if err != nil {
		return model.InstanceSettings{}, fmt.Errorf("encode settings: %w", err)
	}
	var actor any
	if updatedBy > 0 {
		actor = updatedBy
	}

	if _, err := s.client.Pool.Exec(ctx, `
INSERT INTO settings (key, value, updated_by, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (key) DO UPDATE SET
	value = excluded.value, updated_by = excluded.updated_by, updated_at = now()`,
		settingsKey, encoded, actor); err != nil {
		return model.InstanceSettings{}, fmt.Errorf("save settings: %w", err)
	}
	return in, nil
}
