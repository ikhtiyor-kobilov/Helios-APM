package investigate

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// The caller's timeout budget.
//
// The DEPENDENCY_TIMEOUT playbook's strongest condition is "the dependency's
// p99 exceeds the caller's own timeout", and until this file existed nothing
// populated the number, so that condition was permanently unevaluable and the
// rule matched on its weaker halves alone.
//
// The budget is read, never assumed. Two sources, in this order:
//
//  1. the span, when the instrumentation exported the budget as an attribute.
//     That is what the running process was actually using, whatever the source
//     at head now says, so it wins.
//  2. the caller's own source, through the optional code-intelligence port.
//     The indexer records a budget only where the source states its unit.
//
// Neither available leaves TimeoutNS at zero, which the rule reads as "nobody
// measured this" and drops from its denominator. A default here would accuse a
// batch job that legitimately waits a minute of blowing a budget invented for
// it.

// CodeIntel is the code-intelligence read the pipeline needs: what timeout the
// service's own source configures for a kind of outbound call.
//
// Optional, like the change log and the registry. Most of an estate has no
// repository connected, and an engine without this port loses one condition
// rather than an answer.
type CodeIntel interface {
	TimeoutBudgetMS(ctx context.Context, service, connectionType string) (float64, bool, error)
}

// attributeUnits are the suffixes that declare a numeric attribute's unit.
// Longest first: `_milliseconds` also ends in `s`.
var attributeUnits = []struct {
	suffix string
	ms     float64
}{
	{"_milliseconds", 1}, {".milliseconds", 1},
	{"_millis", 1}, {".millis", 1},
	{"_ms", 1}, {".ms", 1},
	{"_seconds", 1000}, {".seconds", 1000},
	{"_secs", 1000}, {"_sec", 1000}, {"_s", 1000}, {".s", 1000},
	{"_micros", 0.001}, {"_us", 0.001},
	{"_nanos", 1e-6}, {"_ns", 1e-6},
}

// timeoutAttributeMS reads a timeout budget out of one span attribute, in
// milliseconds.
//
// The key must name a timeout or a deadline, and the unit must be stated —
// either by the key's own suffix (`rpc.timeout_ms`) or by the value
// (`250ms`). A bare `timeout=3` is left unread: it is three seconds in one
// client library and three milliseconds in the next, and a diagnosis built on
// the wrong reading of it is wrong by a factor of a thousand.
func timeoutAttributeMS(key, value string) (float64, bool) {
	lowered := strings.ToLower(strings.TrimSpace(key))
	if !strings.Contains(lowered, "timeout") && !strings.Contains(lowered, "deadline") {
		return 0, false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	// A value that carries its own unit: "250ms", "1.5s", "2m".
	if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
		return float64(duration) / float64(time.Millisecond), true
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	for _, unit := range attributeUnits {
		if strings.HasSuffix(lowered, unit.suffix) {
			return number * unit.ms, true
		}
	}
	return 0, false
}

// budgetFromEvents is the largest timeout budget the incident's own spans
// carried for a component.
//
// The largest, not the smallest, for the same reason the code layer takes the
// maximum: the claim being supported is "the dependency exceeded the budget",
// and a claim that survives the most generous budget observed is one nobody
// has to argue about. The tightest timeout in an estate is usually on a health
// check, and accusing a dependency on the strength of that would be a rule
// that fires on everything.
func budgetFromEvents(events []model.SignalEvent, component string) (float64, bool) {
	best, found := 0.0, false
	for _, event := range events {
		if component != "" && event.Component() != component &&
			event.Dependency != component && event.Service != component {
			continue
		}
		for key, value := range event.Attributes {
			ms, ok := timeoutAttributeMS(key, value)
			if !ok {
				continue
			}
			if !found || ms > best {
				best, found = ms, true
			}
		}
	}
	return best, found
}

// callerOf is the service whose budget is the one in question.
//
// The timeout that matters belongs to the caller, not to the component being
// blamed: when payment is slow, the budget that decides whether order fails is
// configured in order. The timeline knows the pair — an event on the failing
// edge names the caller as its service and the blamed component as its
// dependency — and the blamed component itself is the fallback for an
// incident with no edge in it.
func callerOf(result Investigation, fallback string) string {
	component := result.RootComponent()
	for _, event := range result.Timeline {
		if event.Dependency == component && event.Service != "" {
			return event.Service
		}
	}
	return fallback
}

// applyTimeoutBudget fills in Signals.TimeoutNS from whichever source measured
// it, and leaves it at zero when neither did.
func (e *Engine) applyTimeoutBudget(ctx context.Context, signals *playbook.Signals, result Investigation) {
	if ms, ok := budgetFromEvents(result.Timeline, result.RootComponent()); ok {
		signals.TimeoutNS = millisToNS(ms)
		return
	}
	if e.code == nil {
		return
	}
	caller := callerOf(result, signals.Service)
	if caller == "" {
		return
	}
	ms, ok, err := e.code.TimeoutBudgetMS(ctx, caller, signals.ConnectionType)
	if err != nil {
		// A code layer that cannot answer is a measurement that is missing,
		// not an investigation that failed. It is logged rather than returned
		// so the incident still gets its answer.
		e.logger.Warn("timeout budget unavailable from the code index",
			"service", caller, "error", err)
		return
	}
	if !ok {
		return
	}
	signals.TimeoutNS = millisToNS(ms)
}

func millisToNS(ms float64) uint64 {
	if ms <= 0 {
		return 0
	}
	return uint64(ms * float64(time.Millisecond))
}
