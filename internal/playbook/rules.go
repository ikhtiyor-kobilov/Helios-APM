package playbook

import "github.com/helios-io/helios/internal/model"

// The rules.
//
// Each one is a pattern somebody has diagnosed by hand a hundred times, written
// down once. The conditions are measurements rather than words, so a rule
// cannot fire on a log line that merely mentions the thing it is about.
//
// The order in this file is the order of the spec's list. The order they are
// *offered* in is by confidence, which is computed from how much of each
// pattern was actually observed.

var registry = []rule{
	{
		id:        DBPoolExhaustion,
		title:     "Database connection pool exhaustion",
		condition: "pool utilisation above 95% with requests waiting, and the database itself is not slow",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.PoolUtilisation >= 0.95 {
				matched = append(matched, "the connection pool is at or above 95%")
			}
			if s.WaitingConnections > 0 {
				matched = append(matched, "requests are queued waiting for a connection")
			}
			if s.count(model.EventPoolExhaustion) > 0 {
				matched = append(matched, "a pool exhaustion event was observed")
			}
			// The discriminator. A pool that is full because every query is
			// slow is a slow-query problem wearing a pool's clothes, and the
			// fix is in the other playbook.
			// A latency ratio of zero means nobody measured it, and an
			// unmeasured condition is not evidence for anything.
			if s.SlowQueries == 0 && s.LatencyRatio > 0 && s.LatencyRatio < 3 {
				matched = append(matched, "the queries themselves are not slower than usual")
			}
			return matched, 4
		},
		diagnostics: []Step{
			{Action: "Inspect the active database connections and what they are doing",
				Why: "a pool full of idle-in-transaction connections is a leak, not a capacity problem"},
			{Action: "Inspect the longest-running queries",
				Why: "one statement holding a connection for minutes empties a pool on its own"},
			{Action: "Inspect transaction durations",
				Why: "a transaction left open by an error path holds its connection until the timeout"},
			{Action: "Look for connection leaks in the calling service's recent changes",
				Why: "a missing defer or close is the usual cause, and it arrives with a deploy"},
			{Action: "Compare the pool size against the observed concurrency",
				Why: "the pool may simply be smaller than the traffic now requires"},
		},
		remediation: []Step{
			{Action: "Roll back the deploy that introduced the leak, if one correlates"},
			{Action: "Raise the pool size only after ruling out a leak",
				Why: "a larger pool hides a leak for longer and then exhausts too"},
			{Action: "Add a statement timeout so one query cannot hold a connection indefinitely"},
		},
		metrics:  []string{"db.pool.connections.active", "db.pool.connections.waiting", "db.client.operation.duration"},
		logs:     []string{"severity>=error", "pool"},
		commands: dbPoolCommands,
	},
	{
		id:        SlowQuery,
		title:     "Slow database queries",
		condition: "database call latency well above baseline, with the pool not saturated",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.ConnectionType == "db" {
				matched = append(matched, "the degraded dependency is a database")
			}
			if s.LatencyRatio >= 2 {
				matched = append(matched, "database call latency is at least twice its baseline")
			}
			if s.SlowQueries > 0 || s.count(model.EventDBSlowQuery) > 0 {
				matched = append(matched, "slow statements were observed")
			}
			if s.PoolUtilisation > 0 && s.PoolUtilisation < 0.95 {
				matched = append(matched, "the pool is not saturated, so this is the query and not the queue")
			}
			return matched, 4
		},
		diagnostics: []Step{
			{Action: "Identify the slowest statements in the window",
				Why: "one plan change usually accounts for the whole regression"},
			{Action: "Compare the query plan against a period before the change",
				Why: "a plan that stopped using an index is the most common cause"},
			{Action: "Check table and index bloat, and when statistics were last collected"},
			{Action: "Check for lock waits",
				Why: "a blocked query is slow without being expensive, which the plan will not show"},
		},
		remediation: []Step{
			{Action: "Collect fresh statistics on the affected tables"},
			{Action: "Add or restore the index the plan expects"},
			{Action: "Add a statement timeout so a pathological plan degrades one request rather than the pool"},
		},
		metrics:  []string{"db.client.operation.duration"},
		commands: slowQueryCommands,
	},
	{
		id:        DependencyTimeout,
		title:     "Dependency timeout",
		condition: "a downstream dependency's latency has passed the caller's timeout",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.count(model.EventTimeout) > 0 {
				matched = append(matched, "timeouts were observed")
			}
			if s.Dependency != "" {
				matched = append(matched, "the failures are on a call to "+s.Dependency)
			}
			if s.LatencyRatio >= 2 {
				matched = append(matched, "dependency latency is at least twice its baseline")
			}
			if s.TimeoutNS > 0 && s.P99NS >= s.TimeoutNS {
				matched = append(matched, "the p99 has reached the configured timeout")
			}
			return matched, 4
		},
		diagnostics: []Step{
			{Action: "Inspect the dependency's own latency and error rate",
				Why: "the caller's timeout is a symptom; the callee's latency is the fact"},
			{Action: "Inspect the timeout configuration on the calling side",
				Why: "a timeout shorter than the dependency's p99 turns a slow day into an outage"},
			{Action: "Inspect the retry policy",
				Why: "retries against a slow dependency multiply the load that made it slow"},
			{Action: "Check whether a circuit breaker exists and whether it opened"},
			{Action: "Check the dependency's own health and recent deploys"},
		},
		remediation: []Step{
			{Action: "Open the circuit breaker, or add one, so failures fail fast"},
			{Action: "Reduce or disable retries against the failing dependency"},
			{Action: "Raise the timeout only if the dependency's normal latency genuinely needs it"},
		},
		metrics:  []string{"http.client.request.duration", "rpc.client.duration"},
		traces:   []string{"status=error"},
		commands: dependencyCommands,
	},
	{
		id:        CacheLatency,
		title:     "Cache degradation",
		condition: "cache latency or miss rate up, with the load moving to the origin",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.ConnectionType == "cache" || s.count(model.EventCacheFailure) > 0 {
				matched = append(matched, "the degraded dependency is a cache")
			}
			if s.LatencyRatio >= 2 {
				matched = append(matched, "cache call latency is at least twice its baseline")
			}
			if s.CacheHitRatio > 0 && s.CacheHitRatio < 0.8 {
				matched = append(matched, "the hit ratio has fallen below 80%")
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Inspect cache latency and its slow-command log",
				Why: "one O(n) command against a large key blocks a single-threaded cache entirely"},
			{Action: "Inspect memory usage and the eviction rate",
				Why: "an evicting cache is a cache that has become a slow proxy to the origin"},
			{Action: "Check the hit ratio against its baseline",
				Why: "a fallen hit ratio moves the whole load to the database behind it"},
			{Action: "Check for a key with unusual size or traffic"},
		},
		remediation: []Step{
			{Action: "Raise the memory limit or shorten the TTLs causing the evictions"},
			{Action: "Move the expensive command off the hot path"},
			{Action: "Make the cache optional on this path so a cache outage degrades rather than fails"},
		},
		metrics:  []string{"cache.hit_ratio", "db.client.operation.duration"},
		commands: cacheCommands,
	},
	{
		id:        QueueLag,
		title:     "Consumer lag",
		condition: "consumer lag rising while the producers keep producing",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.QueueLagSeconds > 0 {
				matched = append(matched, "consumer lag is above zero and rising")
			}
			if s.ConnectionType == "messaging" || s.count(model.EventQueueLag) > 0 {
				matched = append(matched, "the affected dependency is a broker")
			}
			if s.QueueLagSeconds >= 60 {
				matched = append(matched, "lag has passed a minute")
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Read the consumer group's lag per partition",
				Why: "lag on one partition is a hot key; lag on all of them is a slow consumer"},
			{Action: "Inspect the consumer's processing latency",
				Why: "lag is production rate minus consumption rate, and this is the second half"},
			{Action: "Check whether the consumer is rebalancing repeatedly"},
			{Action: "Check what the consumer calls, and whether that is what is slow"},
		},
		remediation: []Step{
			{Action: "Scale the consumer group up to the partition count"},
			{Action: "Fix the downstream call the consumer is blocked on"},
			{Action: "Increase the partition count if consumers are already at the limit"},
		},
		metrics:  []string{"messaging.consumer.lag"},
		commands: kafkaCommands,
	},
	{
		id:        HTTP5xxSpike,
		title:     "HTTP 5xx spike",
		condition: "the share of 5xx responses is far above baseline",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.HTTP5xxShare >= 0.05 {
				matched = append(matched, "at least 5% of responses are 5xx")
			}
			if s.BaselineErrorRate > 0 && s.ErrorRate >= 3*s.BaselineErrorRate {
				matched = append(matched, "the error rate is at least three times its baseline")
			}
			if s.count(model.EventError) > 0 {
				matched = append(matched, "server errors were observed")
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Group the errors by fingerprint",
				Why: "a spike is almost always one issue, and the count is the least useful part of it"},
			{Action: "Open a failing trace end to end",
				Why: "the 5xx is returned by the outermost service and caused by the innermost"},
			{Action: "Check what deployed recently on the failing path"},
			{Action: "Check whether the errors are confined to one endpoint, tenant or version"},
		},
		remediation: []Step{
			{Action: "Roll back the correlated deploy"},
			{Action: "Shed load on the affected endpoint if the cause is capacity"},
		},
		logs:     []string{"severity>=error"},
		traces:   []string{"status=error"},
		commands: logCommands,
	},
	{
		id:        ConnectionRefused,
		title:     "Connection refused",
		condition: "connections to a dependency are being refused outright",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.count(model.EventDependencyFailure) > 0 {
				matched = append(matched, "dependency calls are failing rather than slowing")
			}
			// Refused connections fail immediately, which is what separates
			// this from a timeout: the latency does not rise at all.
			if s.LatencyRatio > 0 && s.LatencyRatio < 1.5 {
				matched = append(matched, "latency did not rise, so the calls are failing immediately")
			}
			if s.Dependency != "" {
				matched = append(matched, "the failures are on calls to "+s.Dependency)
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Check whether the dependency has any healthy instances at all"},
			{Action: "Check DNS resolution and the resolved address from the caller",
				Why: "a stale record sends every connection to an address nothing is listening on"},
			{Action: "Check the network policy or security group between the two"},
			{Action: "Check whether the dependency is restarting in a loop"},
		},
		remediation: []Step{
			{Action: "Restore an instance of the dependency"},
			{Action: "Correct the address or the policy that changed"},
		},
		commands: connectivityCommands,
	},
	{
		id:        HighP99Latency,
		title:     "High tail latency",
		condition: "p99 far above baseline while the median is not",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.LatencyRatio >= 2 {
				matched = append(matched, "p99 is at least twice its baseline")
			}
			if s.ErrorRate < 0.02 {
				matched = append(matched, "the error rate is still low, so this is latency rather than failure")
			}
			if s.count(model.EventMetricAnomaly) > 0 {
				matched = append(matched, "a latency anomaly was confirmed")
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Open the latency heatmap and pick a cell in the slow band",
				Why: "a percentile hides whether the distribution grew a second hump or simply shifted"},
			{Action: "Diff the attributes of the slow requests against the fast ones",
				Why: "the slow hump usually shares a tenant, a region, a version or one statement"},
			{Action: "Check the dependencies of the affected endpoint"},
			{Action: "Check garbage collection and CPU on the affected instances"},
		},
		remediation: []Step{
			{Action: "Address whatever the attribute diff identified"},
			{Action: "Add a timeout to the slow path so the tail cannot grow without bound"},
		},
		metrics: []string{"http.server.request.duration"},
		traces:  []string{"min_duration"},
	},
	{
		id:        MemoryPressure,
		title:     "Memory pressure",
		condition: "memory utilisation near its limit",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.Memory >= 0.85 {
				matched = append(matched, "memory is at or above 85% of its limit")
			}
			if s.LatencyRatio >= 1.5 {
				matched = append(matched, "latency rose alongside it, which is what collection pauses look like")
			}
			return matched, 2
		},
		diagnostics: []Step{
			{Action: "Take a heap profile and compare it against a healthy period",
				Why: "the flamegraph names the type that grew, which the metric cannot"},
			{Action: "Check for restarts caused by the out-of-memory killer"},
			{Action: "Check whether the growth is steady, which is a leak, or stepped, which is load"},
		},
		remediation: []Step{
			{Action: "Roll back the deploy that correlates with the growth"},
			{Action: "Raise the limit only as a holding action while the leak is found"},
		},
		metrics:  []string{"process.runtime.memory", "container.memory.usage"},
		commands: resourceCommands,
	},
	{
		id:        CPUSaturation,
		title:     "CPU saturation",
		condition: "CPU near its limit with latency rising",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.CPU >= 0.85 {
				matched = append(matched, "CPU is at or above 85% of its limit")
			}
			if s.LatencyRatio >= 1.5 {
				matched = append(matched, "latency rose alongside it")
			}
			return matched, 2
		},
		diagnostics: []Step{
			{Action: "Take a CPU profile and read the widest frame",
				Why: "saturation is a symptom; the profile names the function"},
			{Action: "Check whether throughput rose, which is capacity, or stayed flat, which is a regression"},
			{Action: "Check for throttling against the configured limit"},
		},
		remediation: []Step{
			{Action: "Scale out if throughput genuinely rose"},
			{Action: "Roll back the change that made the same traffic cost more"},
		},
		metrics:  []string{"process.cpu.utilization", "container.cpu.usage"},
		commands: resourceCommands,
	},
	{
		id:        DiskPressure,
		title:     "Disk pressure",
		condition: "disk utilisation near full",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.Disk >= 0.85 {
				matched = append(matched, "disk is at or above 85% full")
			}
			if s.Disk >= 0.95 {
				matched = append(matched, "disk is above 95%, where most databases stop accepting writes")
			}
			return matched, 2
		},
		diagnostics: []Step{
			{Action: "Find what is consuming the space"},
			{Action: "Check log and WAL growth first",
				Why: "an unrotated log and a replication slot nobody consumes are the two usual answers"},
			{Action: "Check whether a retention or cleanup job has stopped running"},
		},
		remediation: []Step{
			{Action: "Restore the cleanup job rather than deleting by hand"},
			{Action: "Extend the volume if the growth is genuine"},
		},
		metrics:  []string{"system.filesystem.usage"},
		commands: resourceCommands,
	},
	{
		id:        RetryStorm,
		title:     "Retry storm",
		condition: "retries outnumber first attempts while the dependency is already failing",
		match: func(s Signals) ([]string, int) {
			var matched []string
			if s.RetryRatio >= 1 {
				matched = append(matched, "there are at least as many retries as first attempts")
			}
			if s.count(model.EventTimeout) > 0 || s.count(model.EventDependencyFailure) > 0 {
				matched = append(matched, "the dependency being retried is failing")
			}
			if s.ErrorRate > s.BaselineErrorRate*3 {
				matched = append(matched, "the error rate is far above baseline")
			}
			return matched, 3
		},
		diagnostics: []Step{
			{Action: "Identify which client is retrying and how many times",
				Why: "three layers each retrying three times is twenty-seven attempts per request"},
			{Action: "Check whether the retries have jitter and a backoff",
				Why: "synchronised retries arrive as one wave and keep the dependency down"},
			{Action: "Check whether a circuit breaker exists on that path"},
			{Action: "Check whether the retried operation is idempotent",
				Why: "if it is not, the retries are also a correctness problem"},
		},
		remediation: []Step{
			{Action: "Reduce the retry budget on the outermost caller first"},
			{Action: "Add exponential backoff with jitter"},
			{Action: "Add a circuit breaker so the storm cannot start"},
		},
		metrics: []string{"http.client.request.duration"},
		traces:  []string{"status=error"},
	},
}
