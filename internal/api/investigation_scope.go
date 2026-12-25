package api

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/intelligence/rca"
	"github.com/sirius-io/sirius/internal/investigate"
	"github.com/sirius-io/sirius/internal/model"
)

// The worker investigates an incident over the whole estate, because a cause is
// often in a service other than the one that broke. That answer names services
// a scoped caller may not see, in its graph, its evidence and its sentences, so
// such a caller is never handed it: theirs is computed again over the services
// they may see, for the same window.

const (
	// scopedInvestigationTimeout bounds one computation. It is not the
	// request's own deadline: several requests of one page wait for it.
	scopedInvestigationTimeout = 45 * time.Second
	// scopedInvestigationsKept is how many answers are held. The incident page
	// asks for five parts of one investigation at once.
	scopedInvestigationsKept = 64
)

type scopedInvestigation struct {
	done   chan struct{}
	result investigate.Investigation
	err    error
}

// scopedInvestigations remembers what was computed for each scope. An entry is
// keyed by when the stored investigation was computed, so a fresh one replaces
// it without anything having to be invalidated.
type scopedInvestigations struct {
	mu      sync.Mutex
	entries map[string]*scopedInvestigation
	order   []string
}

func scopedKey(incidentID int64, computedAt time.Time, allowed []string) string {
	services := slices.Clone(allowed)
	slices.Sort(services)
	return strconv.FormatInt(incidentID, 10) + "\n" +
		strconv.FormatInt(computedAt.UnixNano(), 10) + "\n" + strings.Join(services, "\n")
}

// get returns the remembered answer, computing it once however many ask.
func (c *scopedInvestigations) get(ctx context.Context, key string, compute func(context.Context) (investigate.Investigation, error)) (investigate.Investigation, error) {
	c.mu.Lock()
	entry, found := c.entries[key]
	if !found {
		entry = &scopedInvestigation{done: make(chan struct{})}
		if c.entries == nil {
			c.entries = map[string]*scopedInvestigation{}
		}
		c.entries[key] = entry
		c.order = append(c.order, key)
		if len(c.order) > scopedInvestigationsKept {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		go func() {
			// Not the first caller's context: their closing the page must not
			// fail everybody else who is waiting for the same answer.
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), scopedInvestigationTimeout)
			defer cancel()
			entry.result, entry.err = compute(work)
			if entry.err != nil {
				c.forget(key, entry)
			}
			close(entry.done)
		}()
	}
	c.mu.Unlock()

	select {
	case <-entry.done:
		return entry.result, entry.err
	case <-ctx.Done():
		return investigate.Investigation{}, ctx.Err()
	}
}

// forget drops a failed entry, so the next request tries again.
func (c *scopedInvestigations) forget(key string, entry *scopedInvestigation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[key] != entry {
		return
	}
	delete(c.entries, key)
	c.order = slices.DeleteFunc(c.order, func(k string) bool { return k == key })
}

// investigationWithin is the stored investigation as this scope may see it.
func (s *Server) investigationWithin(ctx context.Context, one incident.Incident, stored investigate.Investigation, allowed []string) (investigate.Investigation, error) {
	if allowed == nil {
		return stored, nil
	}
	return s.scopedInvestigations.get(ctx, scopedKey(one.ID, stored.ComputedAt, allowed),
		func(ctx context.Context) (investigate.Investigation, error) {
			return s.investigator.Investigate(ctx, investigate.Request{
				IncidentID:      one.ID,
				Range:           stored.Range,
				Environment:     one.Environment,
				Service:         one.Service,
				Source:          stored.Source,
				StartedAt:       one.StartedAt,
				ResolvedAt:      one.ResolvedAt,
				AllowedServices: allowed,
			})
		})
}

// snapshotWithin is the analysis frozen when an alert fired, as this scope may
// see it. One that cannot be read cannot be judged either, so it is withheld.
func snapshotWithin(raw json.RawMessage, allowed []string) json.RawMessage {
	if allowed == nil || len(raw) == 0 {
		return raw
	}
	var result model.RCAResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil
	}
	if result.Algorithm == "" && len(result.Causes) == 0 {
		return raw // "{}": no analysis was taken
	}
	restricted, err := json.Marshal(rca.Restrict(result, allowed))
	if err != nil {
		return nil
	}
	return restricted
}
