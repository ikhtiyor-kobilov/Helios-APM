package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// ProfileWriter inserts profile samples.
//
// Profiles do not travel through the collector's ring buffer and WAL the way
// spans, logs and metrics do: a profile arrives as one complete file on an API
// request, so there is nothing to batch across requests and nothing to
// reassemble after a crash — the profiler still holds the next one and the
// window it describes is already over. The endpoint therefore writes straight
// through and reports the failure to the sender, who can retry.
type ProfileWriter struct {
	client *Client
}

func NewProfileWriter(c *Client) *ProfileWriter { return &ProfileWriter{client: c} }

// leaf is absent: the table materialises it from stack, so the two cannot
// disagree.
const insertProfiles = `INSERT INTO %s.profiles (
	timestamp,
	service_name, service_version, deployment_env,
	profile_type, sample_type, sample_unit,
	stack, value, labels
)`

// WriteProfiles inserts one profile's samples. The batch is atomic: half a
// flamegraph is worse than none, because the missing half is invisible.
func (w *ProfileWriter) WriteProfiles(ctx context.Context, samples []model.ProfileSample) error {
	if len(samples) == 0 {
		return nil
	}

	batch, err := w.client.Conn.PrepareBatch(ctx, fmt.Sprintf(insertProfiles, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare profile batch: %w", err)
	}

	fallback := time.Now().UTC()

	for i := range samples {
		s := &samples[i]

		ts := s.Timestamp
		if ts.IsZero() {
			ts = fallback
		}

		if err := batch.Append(
			ts.UTC(),

			s.ServiceName,
			s.ServiceVersion,
			s.DeploymentEnv,

			s.ProfileType,
			s.SampleType,
			s.SampleUnit,

			nonNilStrings(s.Stack),
			s.Value,
			nonNilMap(s.Labels),
		); err != nil {
			return fmt.Errorf("append profile sample: %w", err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send profile batch: %w", err)
	}
	return nil
}

// nonNilStrings mirrors nonNilMap: the driver encodes a nil slice as NULL,
// which an Array column refuses.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
