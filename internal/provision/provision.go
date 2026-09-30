// Package provision gives a newly discovered service its first protection.
//
// A tool that watches nothing until somebody configures it is silent in the
// week it is most needed: a service is connected, everyone looks at the charts
// for an afternoon, and then nobody writes a rule. What is here is the answer
// to "what would a careful operator have set up anyway", written the moment
// discovery sees a service for the first time.
//
// It is deliberately small. Defaults that fire on nothing real are worse than
// no defaults at all, because a team that learns to ignore the alerts ignores
// the true one too. So: one promise, and three rules that between them cover
// the three ways a service fails — it stops answering, it answers wrongly, or
// it answers slowly.
//
// Everything here is pure. Writing the plan down is the store's job, deciding
// when to is the recorder's, and this file is only the opinion.
package provision

import (
	"strings"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/slo"
)

// Plan is what a service gets on the day it is discovered.
type Plan struct {
	SLOs  []slo.Objective
	Rules []alerting.Rule
}

// Empty reports whether there is nothing to write.
func (p Plan) Empty() bool { return len(p.SLOs) == 0 && len(p.Rules) == 0 }

const (
	// availabilityTarget is three nines. It is the number most teams would
	// have picked, and it is high enough that a real outage spends budget
	// visibly while a single failed request does not.
	availabilityTarget = 0.999
	// windowDays is the rolling window the budget is measured over.
	windowDays = 30
	// errorRateThreshold is a 0..1 fraction, because that is the unit the
	// evaluator's sample carries. Five percent of requests failing is not a
	// blip on any service anybody would connect.
	errorRateThreshold = 0.05
	// heartbeatPatience is how long silence lasts before it is reported. Ten
	// minutes survives a deploy, a rolling restart and a quiet minute; an hour
	// would not be worth having.
	heartbeatPatience = 10 * time.Minute
	// sigma is how far from the fitted baseline counts as a deviation. Three
	// is the usual starting point, and the rule stays quiet until a model
	// exists — see alerting.Rule.evaluateBaseline.
	sigma = 3
	// hold is how long a condition must last before anybody is told. One
	// evaluation is a spike; five minutes is a problem.
	hold = 5 * time.Minute
)

// Defaults is the plan for one service. A nameless service gets nothing: it is
// a malformed agent rather than a service, and provisioning for it would fill
// the console with rules watching a series that will never report.
//
// "unknown_service" is the same case spelled the way the OpenTelemetry spec
// spells it — SDKs send it, some with ":<language>" appended, and the receiver
// fills it in for a resource with no name. Every unnamed agent in an estate
// lands on it, so its "availability" would be the sum of unrelated processes.
func Defaults(service, environment string) Plan {
	if service == "" || strings.HasPrefix(service, "unknown_service") {
		return Plan{}
	}

	objective := slo.Objective{
		Name:        "Availability",
		Service:     service,
		Environment: environment,
		Kind:        slo.KindAvailability,
		Target:      availabilityTarget,
		WindowDays:  windowDays,
		Enabled:     true,
		Origin:      slo.OriginAutomatic,
	}
	// No latency objective. Its threshold has to be a rung on
	// slo.LatencyLadder, and on the day a service is discovered there is no
	// measurement to choose one from — a guessed error budget is worse than no
	// error budget, because releases get frozen on it. The baseline rule below
	// watches latency without needing a number.

	rules := []alerting.Rule{
		{
			Name:        "No telemetry",
			Kind:        alerting.KindHeartbeat,
			Service:     service,
			Environment: environment,
			Severity:    alerting.SeverityWarning,
			Enabled:     true,
			Origin:      alerting.OriginAutomatic,
			Definition: alerting.Definition{
				StaleAfterSeconds: int(heartbeatPatience.Seconds()),
			},
			// No For: the patience is already in the definition, and holding a
			// heartbeat open for another five minutes would only delay it.
		},
		{
			Name:        "Error rate above 5%",
			Kind:        alerting.KindThreshold,
			Service:     service,
			Environment: environment,
			Severity:    alerting.SeverityCritical,
			Enabled:     true,
			Origin:      alerting.OriginAutomatic,
			For:         hold,
			Definition: alerting.Definition{
				Metric:     alerting.MetricErrorRate,
				Comparator: alerting.Above,
				Threshold:  errorRateThreshold,
			},
		},
		{
			Name:        "Latency above baseline",
			Kind:        alerting.KindBaselineDeviation,
			Service:     service,
			Environment: environment,
			Severity:    alerting.SeverityWarning,
			Enabled:     true,
			Origin:      alerting.OriginAutomatic,
			For:         hold,
			Definition: alerting.Definition{
				Metric: alerting.MetricLatencyP99,
				Sigma:  sigma,
			},
		},
	}

	// Nothing is bound to a channel. A fresh instance has none, and a default
	// that picked one would page whoever happened to be configured first.
	return Plan{SLOs: []slo.Objective{objective}, Rules: rules}
}
