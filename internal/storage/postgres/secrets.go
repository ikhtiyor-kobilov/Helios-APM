package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/sirius-io/sirius/internal/secretbox"
)

// Where a sealed value lives, authenticated with it. A channel is saved before
// it has an id, so its place is the table; an account's seed is tied to the
// account, so one person's row cannot be given another's second factor.
const channelPlace = "notification_channels.config"

func totpPlace(userID int64) string { return fmt.Sprintf("user_totp.secret/%d", userID) }

// sealConfig turns a channel's config into what the JSONB column holds: the
// object itself without a key, a JSON string of the sealed object with one.
func sealConfig(box *secretbox.Box, config []byte) ([]byte, error) {
	if !box.HasKey() {
		return config, nil
	}
	sealed, err := box.Seal(channelPlace, string(config))
	if err != nil {
		return nil, err
	}
	return json.Marshal(sealed)
}

func openConfig(box *secretbox.Box, stored []byte) (config []byte, current bool, err error) {
	var sealed string
	if json.Unmarshal(stored, &sealed) != nil {
		// An object: written without a key.
		return stored, !box.HasKey(), nil
	}
	plain, current, err := box.Open(channelPlace, sealed)
	return []byte(plain), current, err
}

// SealSecrets brings every stored secret under the current key and returns how
// many it rewrote. It runs at startup: that is what encrypts the rows written
// before a key was set and moves the rest off a key being replaced. A value
// that does not open is an error, so a server given the wrong key says so when
// it starts rather than at the next sign-in or the next page nobody receives.
func (c *Client) SealSecrets(ctx context.Context) (int, error) {
	rewritten := 0
	err := pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		type row struct {
			id     int64
			stored string
		}
		read := func(query string) ([]row, error) {
			rows, err := tx.Query(ctx, query)
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
				var one row
				return one, r.Scan(&one.id, &one.stored)
			})
		}

		// Locked, so a second replica starting now waits and then finds
		// nothing left to do.
		factors, err := read(`SELECT user_id, secret FROM user_totp ORDER BY user_id FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("read second factors: %w", err)
		}
		for _, f := range factors {
			plain, current, err := c.secrets.Open(totpPlace(f.id), f.stored)
			if err != nil {
				return fmt.Errorf("second factor of user %d: %w", f.id, err)
			}
			if current {
				continue
			}
			sealed, err := c.secrets.Seal(totpPlace(f.id), plain)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE user_totp SET secret = $2 WHERE user_id = $1`, f.id, sealed); err != nil {
				return fmt.Errorf("seal second factor of user %d: %w", f.id, err)
			}
			rewritten++
		}

		channels, err := read(`SELECT id, config::text FROM notification_channels ORDER BY id FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("read channels: %w", err)
		}
		for _, ch := range channels {
			plain, current, err := openConfig(c.secrets, []byte(ch.stored))
			if err != nil {
				return fmt.Errorf("config of channel %d: %w", ch.id, err)
			}
			if current {
				continue
			}
			sealed, err := sealConfig(c.secrets, plain)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE notification_channels SET config = $2 WHERE id = $1`, ch.id, sealed); err != nil {
				return fmt.Errorf("seal config of channel %d: %w", ch.id, err)
			}
			rewritten++
		}
		return nil
	})
	return rewritten, err
}
