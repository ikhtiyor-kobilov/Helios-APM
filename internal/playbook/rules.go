package playbook

import "github.com/sirius-io/sirius/internal/model"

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
			var c conditions
			// Without a saturated pool this is not a weak match, it is the
			// wrong playbook.
			c.require(s.PoolUtilisation >= 0.95 || s.count(model.EventPoolExhaustion) > 0,
				"the connection pool reached its limit")
			c.check(s.WaitingConnections > 0, "requests are queued waiting for a connection")
			c.check(s.count(model.EventPoolExhaustion) > 0, "a pool exhaustion event was observed")
			// The discriminator. A pool that is full because every query is
			// slow is a slow-query problem wearing a pool's clothes, and the
			// fix is in the other playbook.
			c.measure(s.DBLatencyRatio > 0, s.SlowQueries == 0 && s.DBLatencyRatio < 3,
				"the queries themselves are not slower than usual")
			return c.result()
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
				Why: "when every connection is busy and none is slow, the pool is smaller than the traffic needs"},
		},
		remediation: []Step{
			{Action: "Close the connection on every way out of the code that opened it, including when it throws", Risk: RiskLow,
				Why: "a connection left in an open transaction stays taken until the process dies"},
			{Action: "Roll back the deploy that introduced the leak, if one correlates", Risk: RiskMedium,
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
			{Action: "Raise the pool size only after ruling out a leak", Risk: RiskMedium,
				Why:     "a larger pool hides a leak for longer and then exhausts too",
				Caution: "every connection takes memory on the database, and all replicas together must stay under its max_connections",
				Undo:    "set the old size back and restart the service"},
			{Action: "Limit how long a transaction may sit idle (idle_in_transaction_session_timeout in PostgreSQL)", Risk: RiskMedium,
				Why:     "a statement timeout does not help here: it only runs while a statement is executing",
				Caution: "a transaction that is idle on purpose is cut off with an error",
				Undo:    "set it back to 0; new sessions take it without a restart"},
		},
		verify: "Under the same traffic the pool stays below 95% and nothing waits for a connection",
		// The settled names, then the ones the OpenTelemetry Java agent still
		// sends for HikariCP: a Java service's pool chart is under those.
		metrics: []string{"db.client.connection.count", "db.client.connection.pending_requests", "db.client.operation.duration",
			"db.client.connections.usage", "db.client.connections.pending_requests"},
		logs: []string{"severity>=error", "pool"},
	},
	{
		id:        SlowQuery,
		title:     "Slow database queries",
		condition: "database call latency well above baseline, with the pool not saturated",
		match: func(s Signals) ([]string, int) {
			var c conditions
			// Measured on the database. That the service is slow, or that it has
			// a database at all, is not evidence that the database is why.
			c.require(s.SlowQueries > 0 || s.DBLatencyRatio >= 2,
				"the database's own calls are slow")
			c.measure(s.DBLatencyRatio > 0, s.DBLatencyRatio >= 2,
				"database call latency is at least twice its baseline")
			c.check(s.SlowQueries > 0,
				"slow statements were observed")
			c.measure(s.PoolUtilisation > 0, s.PoolUtilisation < 0.95,
				"the pool is not saturated, so this is the query and not the queue")
			return c.result()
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
			{Action: "Collect fresh statistics on the affected tables", Risk: RiskLow},
			{Action: "Add or restore the index the plan expects", Risk: RiskMedium,
				Caution: "building an index blocks writes to the table unless it is built concurrently (CREATE INDEX CONCURRENTLY in PostgreSQL), and it takes disk",
				Undo:    "drop the index"},
			{Action: "Add a statement timeout so a pathological plan degrades one request rather than the pool", Risk: RiskMedium,
				Caution: "reports and migrations that are normally slow are cut off too: set it for the service's own role, not for the whole server",
				Undo:    "set the old value back"},
		},
		verify:  "The p95 of the statement is back at its earlier level",
		metrics: []string{"db.client.operation.duration"},
	},
	{
		id:        QueryAmplification,
		title:     "Statement made many times per request (N+1)",
		condition: "a database statement is made many times per request, each call no slower",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.AmplifiedStatement != "",
				"a statement is made many times per request")
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 1.5,
				"the requests that make it are slower than their baseline")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Open a sample trace and find the parent span the repeated calls hang from",
				Why: "the calls are siblings under one parent, and that parent is the loop"},
			{Action: "Check the change that preceded it for a relation that became lazily loaded, or a query moved inside a loop",
				Why: "an N+1 is almost always introduced by a change to the code, not to the database"},
		},
		remediation: []Step{
			{Action: "Fetch the rows in one statement: a join, an IN list, or the ORM's eager loading", Risk: RiskLow},
			{Action: "Where one statement is not possible, batch the lookups the loop makes", Risk: RiskLow},
			{Action: "If the rows do not change within a request, load them once and reuse them", Risk: RiskLow},
		},
		verify:  "In a new trace the statement is made once or twice per request",
		metrics: []string{"db.client.operation.duration"},
	},
	{
		id:        DependencyTimeout,
		title:     "Dependency timeout",
		condition: "a downstream dependency's latency has passed the caller's timeout",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.count(model.EventTimeout) > 0, "timeouts were observed")
			c.check(s.Dependency != "", "the failures are on a call to "+s.Dependency)
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 2,
				"dependency latency is at least twice its baseline")
			c.measure(s.TimeoutNS > 0 && s.P99NS > 0, s.P99NS >= s.TimeoutNS,
				"the p99 has reached the configured timeout")
			return c.result()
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
			{Action: "Open the circuit breaker, or add one, so failures fail fast", Risk: RiskMedium,
				Caution: "while it is open every call fails at once, including those that would have succeeded",
				Undo:    "close it by hand, or wait: it lets a trial call through by itself"},
			{Action: "Reduce or disable retries against the failing dependency", Risk: RiskLow},
			{Action: "Raise the timeout only if the dependency's normal latency genuinely needs it", Risk: RiskMedium,
				Caution: "requests wait longer, and hold their threads and connections all that time",
				Undo:    "set the old value back"},
		},
		verify:  "The p99 of the call is below the timeout, and timeouts stop",
		metrics: []string{"http.client.request.duration", "rpc.client.duration"},
		traces:  []string{"status=error"},
	},
	{
		id:        CacheLatency,
		title:     "Cache degradation",
		condition: "cache latency or miss rate up, with the load moving to the origin",
		match: func(s Signals) ([]string, int) {
			var c conditions
			// A cache answering with errors is CACHE_ERRORS, and its fixes are not
			// these. This rule needs the cache to have measurably got worse.
			c.require(s.CacheLatencyRatio >= 2 || (s.CacheHitRatio > 0 && s.CacheHitRatio < 0.8),
				"the cache is slower, or misses more, than it did")
			c.measure(s.CacheLatencyRatio > 0, s.CacheLatencyRatio >= 2,
				"cache call latency is at least twice its baseline")
			c.measure(s.CacheHitRatio > 0, s.CacheHitRatio < 0.8,
				"the hit ratio has fallen below 80%")
			return c.result()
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
			{Action: "Raise the memory limit or shorten the TTLs causing the evictions", Risk: RiskMedium,
				Caution: "more memory must be free on the host, and shorter TTLs send more reads to the database",
				Undo:    "set the old limit or TTL back"},
			{Action: "Move the expensive command off the hot path", Risk: RiskLow},
			{Action: "Make the cache optional on this path so a cache outage degrades rather than fails", Risk: RiskMedium,
				Caution: "without the cache its whole load goes to the database: check first that it can carry it",
				Undo:    "turn the fallback off again"},
		},
		verify:  "The hit ratio is above 80% and cache latency is back at its usual level",
		metrics: []string{"redis.keyspace.hits", "redis.keyspace.misses", "db.client.operation.duration"},
	},
	{
		id:        CacheErrors,
		title:     "Cache commands are failing",
		condition: "calls to the cache return errors rather than slow answers",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.count(model.EventCacheFailure) > 0, "calls to the cache are failing")
			c.check(s.ErrorRate > 0, "the service's requests are failing with them")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Read the error message of a failing cache call",
				Why: "a wrong key type, a full memory, a refused login and a timeout have nothing in common but the word cache"},
			{Action: "If it says WRONGTYPE, find every place that writes that key and compare the commands they use",
				Why: "a key has one type: one writer using SET breaks every reader using HGETALL, and the writer never sees an error"},
			{Action: "If it says OOM, check the memory limit and the eviction policy"},
		},
		remediation: []Step{
			{Action: "Keep one type per key, and delete a key to invalidate it instead of writing a marker into it", Risk: RiskLow},
			{Action: "Delete the broken keys once the fix is out, or they keep failing until they expire", Risk: RiskMedium,
				Caution: "the next reads of these keys go to the database, and a value kept only in the cache is lost",
				Undo:    "none: the values are built again from the database"},
			{Action: "Make the cache optional on this path so a cache failure degrades rather than fails", Risk: RiskMedium,
				Caution: "without the cache its whole load goes to the database: check first that it can carry it",
				Undo:    "turn the fallback off again"},
		},
		verify: "Cache calls stop failing",
		logs:   []string{"severity>=error"},
		traces: []string{"status=error"},
	},
	{
		id:        QueueLag,
		title:     "Consumer lag",
		condition: "consumer lag rising while the producers keep producing",
		match: func(s Signals) ([]string, int) {
			var c conditions
			// Measured lag or a broker saying so. Talking to a broker, or failing
			// to, is not lag, and the advice below does nothing for either.
			c.require(s.QueueLagSeconds > 0 || s.QueueLagMessages > 0 || s.count(model.EventQueueLag) > 0,
				"consumer lag was measured")
			c.measure(s.QueueLagSeconds > 0, s.QueueLagSeconds >= 60, "lag has passed a minute")
			c.measure(s.QueueLagMessages > 0, s.QueueLagMessages >= 1000, "more than a thousand messages are waiting")
			return c.result()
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
			{Action: "Scale the consumer group up to the partition count", Risk: RiskMedium,
				Caution: "the group stops reading for a moment while it rebalances",
				Undo:    "scale the group back"},
			{Action: "Fix the downstream call the consumer is blocked on", Risk: RiskLow},
			{Action: "Increase the partition count if consumers are already at the limit", Risk: RiskHigh,
				Caution: "keys move to other partitions, so messages of one key can be read out of order",
				Undo:    "none: partitions cannot be removed, only the topic made again"},
		},
		verify:  "Lag falls and stays near zero at peak traffic",
		metrics: []string{"kafka.consumer_group.lag"},
	},
	{
		id:        BrokerFailure,
		title:     "Message broker calls are failing",
		condition: "calls to a message broker fail, with no lag measured",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.ConnectionType == "messaging" || s.MessagingSystem != "",
				"the failing dependency is a message broker")
			c.require(s.count(model.EventDependencyFailure) > 0 || s.count(model.EventTimeout) > 0,
				"calls to the broker are failing")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Read the error message of a failing broker call",
				Why: "a failed login, a missing topic and a refused connection each have their own fix"},
			{Action: "Check the credentials and the access rules the client uses"},
			{Action: "Check the broker's own health, and that the topic exists"},
		},
		remediation: []Step{
			{Action: "Correct the credentials, the access rule or the topic the error names", Risk: RiskLow},
			{Action: "Restore the broker if it is down", Risk: RiskLow},
		},
		verify: "Calls to the broker succeed, and lag does not grow",
		logs:   []string{"severity>=error"},
		traces: []string{"status=error"},
	},
	{
		id:        HTTP5xxSpike,
		symptom:   true,
		title:     "HTTP 5xx spike",
		condition: "the share of 5xx responses is far above baseline",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.count(model.EventError) > 0, "server errors were observed")
			c.measure(s.HTTP5xxShare > 0, s.HTTP5xxShare >= 0.05, "at least 5% of responses are failing")
			c.measure(s.BaselineErrorRate > 0, s.ErrorRate >= 3*s.BaselineErrorRate,
				"the error rate is at least three times its baseline")
			return c.result()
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
			{Action: "Roll back the correlated deploy", Risk: RiskMedium,
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
			{Action: "Shed load on the affected endpoint if the cause is capacity", Risk: RiskHigh,
				Caution: "some users are refused on purpose",
				Undo:    "take the limit off"},
		},
		verify: "The share of 5xx is back at its level before the incident",
		logs:   []string{"severity>=error"},
		traces: []string{"status=error"},
	},
	{
		id:        ConnectionRefused,
		title:     "Connection refused",
		condition: "connections to a dependency are being refused outright",
		match: func(s Signals) ([]string, int) {
			// A broker has a rule of its own, whose advice is about brokers.
			if s.ConnectionType == "messaging" || s.MessagingSystem != "" {
				return nil, 0
			}
			var c conditions
			c.require(s.count(model.EventDependencyFailure) > 0,
				"dependency calls are failing rather than slowing")
			// Refused connections fail immediately, which is what separates
			// this from a timeout: the latency does not rise at all.
			c.measure(s.LatencyRatio > 0, s.LatencyRatio < 1.5,
				"latency did not rise, so the calls are failing immediately")
			c.check(s.Dependency != "", "the failures are on calls to "+s.Dependency)
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Check whether the dependency has any healthy instances at all"},
			{Action: "Check DNS resolution and the resolved address from the caller",
				Why: "a stale record sends every connection to an address nothing is listening on"},
			{Action: "Check the network policy or security group between the two"},
			{Action: "Check whether the dependency is restarting in a loop"},
		},
		remediation: []Step{
			{Action: "Restore an instance of the dependency", Risk: RiskLow},
			{Action: "Correct the address or the policy that changed", Risk: RiskMedium,
				Caution: "a network rule is shared: a wrong one cuts off other services too",
				Undo:    "put the earlier address or rule back"},
		},
		verify: "Calls to the dependency succeed, and it stays up without restarting",
	},
	{
		id:        HighP99Latency,
		symptom:   true,
		title:     "High tail latency",
		condition: "p99 far above baseline while the median is not",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.LatencyRatio >= 2, "p99 is at least twice its baseline")
			c.measure(s.ErrorRate > 0, s.ErrorRate < 0.02,
				"the error rate is still low, so this is latency rather than failure")
			c.check(s.count(model.EventMetricAnomaly) > 0, "a latency anomaly was confirmed")
			return c.result()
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
			{Action: "Address whatever the attribute diff identified", Risk: RiskLow},
			{Action: "Add a timeout to the slow path so the tail cannot grow without bound", Risk: RiskMedium,
				Caution: "requests that used to finish slowly now fail",
				Undo:    "set the old value back"},
		},
		verify:  "p99 is back at its usual level, and the error rate has not risen",
		metrics: []string{"http.server.request.duration"},
		traces:  []string{"min_duration"},
	},
	{
		id:        MemoryPressure,
		title:     "Memory pressure",
		condition: "memory utilisation near its limit",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.Memory >= 0.85, "memory is at or above 85% of its limit")
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 1.5,
				"latency rose alongside it, which is what collection pauses look like")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Take a heap profile and compare it against a healthy period",
				Why: "the flamegraph names the type that grew, which the metric cannot"},
			{Action: "Check for restarts caused by the out-of-memory killer"},
			{Action: "Check whether the growth is steady, which is a leak, or stepped, which is load"},
		},
		remediation: []Step{
			{Action: "Roll back the deploy that correlates with the growth", Risk: RiskMedium,
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
			{Action: "Raise the limit only as a holding action while the leak is found", Risk: RiskMedium,
				Caution: "the container restarts, and the host must have this memory free",
				Undo:    "set the old limit back; the container restarts again"},
		},
		verify:  "Memory stays below 85% of its limit under the same traffic, without restarts",
		metrics: []string{"process.memory.usage", "container.memory.usage.total"},
	},
	{
		id:        CPUSaturation,
		title:     "CPU saturation",
		condition: "CPU near its limit with latency rising",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.CPU >= 0.85, "CPU is at or above 85% of its limit")
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 1.5, "latency rose alongside it")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Take a CPU profile and read the widest frame",
				Why: "saturation is a symptom; the profile names the function"},
			{Action: "Check whether throughput rose, which is capacity, or stayed flat, which is a regression"},
			{Action: "Check for throttling against the configured limit"},
		},
		remediation: []Step{
			{Action: "Scale out if throughput genuinely rose", Risk: RiskMedium,
				Caution: "every new copy opens its own database connections",
				Undo:    "scale back"},
			{Action: "Roll back the change that made the same traffic cost more", Risk: RiskMedium,
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
		},
		verify:  "CPU stays below 85%, and latency is back at its usual level",
		metrics: []string{"process.cpu.utilization", "container.cpu.utilization"},
	},
	{
		id:        CPUThrottling,
		title:     "CPU throttling",
		condition: "a container stalled against its CPU quota with latency rising",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.CPUThrottled >= model.ThrottledSaturation,
				"the container was throttled in at least a quarter of its scheduling periods")
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 1.5, "latency rose alongside it")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Read the container's own nr_throttled and throttled_usec",
				Why: "the kernel's counters, before any exporter has averaged them"},
			{Action: "Compare the runtime's thread or worker count with the quota",
				Why: "a runtime that sizes itself by the host's cores burns a two-core quota in the first few milliseconds of each period"},
			{Action: "Check whether throughput rose, which is capacity, or stayed flat, which is a regression"},
		},
		remediation: []Step{
			{Action: "Size the runtime to the quota: GOMAXPROCS, -XX:ActiveProcessorCount, or the worker count", Risk: RiskLow},
			{Action: "Raise the container's cpus limit if the work genuinely needs it", Risk: RiskMedium,
				Caution: "the host must have these cores free, or its other containers slow down",
				Undo:    "set the old limit back"},
			{Action: "Roll back the change that made the same traffic cost more", Risk: RiskMedium,
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
		},
		verify:  "Fewer than a quarter of the scheduling periods are throttled",
		metrics: []string{"container.cpu.throttling_data.throttled_periods", "container.cpu.throttling_data.periods"},
	},
	{
		id:        DiskPressure,
		title:     "Disk pressure",
		condition: "disk utilisation near full",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.Disk >= 0.85, "disk is at or above 85% full")
			c.check(s.Disk >= 0.95, "disk is above 95%, where most databases stop accepting writes")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Find what is consuming the space"},
			{Action: "Check log and WAL growth first",
				Why: "an unrotated log and a replication slot nobody consumes are the two usual answers"},
			{Action: "Check whether a retention or cleanup job has stopped running"},
		},
		remediation: []Step{
			{Action: "Restore the cleanup job rather than deleting by hand", Risk: RiskHigh,
				Caution: "its first run deletes everything overdue: check what that is, and take a backup",
				Undo:    "only from that backup: what it deleted is gone"},
			{Action: "Extend the volume if the growth is genuine", Risk: RiskMedium,
				Caution: "a volume can be made larger and usually not smaller",
				Undo:    "usually none; the data is not touched"},
		},
		verify:  "Used space stays below 85% and does not grow over a day",
		metrics: []string{"system.filesystem.usage"},
	},
	{
		id:        RetryStorm,
		title:     "Retry storm",
		condition: "retries outnumber first attempts while the dependency is already failing",
		match: func(s Signals) ([]string, int) {
			var c conditions
			c.require(s.RetryRatio >= 1, "there are at least as many retries as first attempts")
			// A statement made fifteen times per request repeats inside one
			// trace exactly as a retry does. It is an N+1, and backing off
			// is the wrong fix for it.
			c.require(s.AmplifiedStatement == "",
				"the repeated calls are not one statement made more often per request")
			c.check(s.count(model.EventTimeout) > 0 || s.count(model.EventDependencyFailure) > 0,
				"the dependency being retried is failing")
			c.measure(s.BaselineErrorRate > 0, s.ErrorRate > s.BaselineErrorRate*3,
				"the error rate is far above baseline")
			return c.result()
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
			{Action: "Reduce the retry budget on the outermost caller first", Risk: RiskLow},
			{Action: "Add exponential backoff with jitter", Risk: RiskLow},
			{Action: "Add a circuit breaker so the storm cannot start", Risk: RiskMedium,
				Caution: "while it is open every call fails at once, including those that would have succeeded",
				Undo:    "close it by hand, or wait: it lets a trial call through by itself"},
		},
		verify:  "Retries are fewer than first attempts, and the dependency answers",
		metrics: []string{"http.client.request.duration"},
		traces:  []string{"status=error"},
	},
	{
		id:        DeployRegression,
		title:     "Deployment regression",
		condition: "a deploy landed and the numbers moved immediately afterwards",
		match: func(s Signals) ([]string, int) {
			var c conditions
			// The ordering is the whole rule. A deploy that followed the
			// failure is not a suspect, and calling it one sends somebody to
			// roll back a version that was fine.
			c.require(s.DeploymentRelated && s.DeploymentLeadSeconds > 0,
				"a deploy landed before the failure started")
			// Close enough to be the same event. An hour is generous for a
			// rollout and short enough that yesterday's release is not a
			// suspect in today's outage.
			c.check(s.DeploymentLeadSeconds <= 3600,
				"the deploy is within an hour of the first bad event")
			c.measure(s.BaselineErrorRate > 0, s.ErrorRate >= 3*s.BaselineErrorRate,
				"the error rate is at least three times what it was before the deploy")
			c.measure(s.LatencyRatio > 0, s.LatencyRatio >= 2,
				"latency is at least twice its pre-deploy baseline")
			return c.result()
		},
		diagnostics: []Step{
			{Action: "Compare the deployed version against the one it replaced",
				Why: "the change is the hypothesis, and the diff is the only place it is written down"},
			{Action: "Check whether the changed files are on the failing code path",
				Why: "a deploy that touched nothing the incident runs through is a coincidence"},
			{Action: "Compare error rate, p99 and throughput either side of the deploy timestamp",
				Why: "a regression moves them at the deploy, not gradually before it"},
			{Action: "Check whether the change altered a timeout, pool size or retry budget",
				Why: "these are the changes whose effect appears only under production concurrency"},
			{Action: "Check whether every instance is on the new version",
				Why: "a half-finished rollout fails for a fraction of requests, which reads as an intermittent fault"},
		},
		remediation: []Step{
			{Action: "Roll back to the previous version and confirm the numbers return", Risk: RiskMedium,
				Why:     "a rollback that changes nothing has disproved the hypothesis, which is also progress",
				Caution: "the release's other changes go with it, and code cannot go back past a schema migration it depends on",
				Undo:    "deploy the newer version again"},
			{Action: "Hold the rollback until the diff is read if the change included a migration", Risk: RiskLow,
				Why: "rolling code back past a schema change makes a second incident"},
			{Action: "Re-release behind a flag once the failing path is understood", Risk: RiskLow},
		},
		verify:  "Error rate and p99 are back at their level before the deploy",
		metrics: []string{"http.server.request.duration"},
		logs:    []string{"severity>=error"},
		traces:  []string{"status=error"},
	},
}
