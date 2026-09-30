package playbook

import (
	"fmt"
	"strings"
)

// Command generation.
//
// Everything here returns text. Nothing here runs anything, and there is no
// function in this package that could — the console renders each command as
// copyable text and the API refuses to serve a destructive one.
//
// The destructive commands are written down anyway, marked as such and dropped
// by safeOnly before they leave the package. That is deliberate: the list of
// what must never be offered is easier to review when it is visible, and a
// future contributor adding a diagnostic beside them sees the grade they have
// to choose.

// serviceRef is how a service is named to the platform. Container and pod
// naming rarely matches the OTLP service name exactly, so the generated
// command uses a label selector rather than an exact name wherever the
// platform supports one.
func serviceRef(target Target, service string) string {
	if service == "" {
		return "<service>"
	}
	return service
}

func logsCommand(target Target, service string) Command {
	switch target.Platform {
	case PlatformKubernetes:
		return Command{
			Label:    "Recent logs",
			Platform: PlatformKubernetes,
			Command: fmt.Sprintf("kubectl logs -n %s -l app.kubernetes.io/name=%s --since=10m --tail=200",
				namespaceOr(target), serviceRef(target, service)),
			Safety:      SafetySafe,
			Explanation: "the last ten minutes from every pod of the service",
		}
	default:
		compose := "docker compose"
		if target.Project != "" {
			compose += " -p " + target.Project
		}
		return Command{
			Label:       "Recent logs",
			Platform:    PlatformDocker,
			Command:     fmt.Sprintf("%s logs %s --since 10m --tail 200", compose, serviceRef(target, service)),
			Safety:      SafetySafe,
			Explanation: "the last ten minutes from the service's container",
		}
	}
}

func namespaceOr(target Target) string {
	if target.Namespace == "" {
		return "default"
	}
	return target.Namespace
}

func logCommands(s Signals, target Target) []Command {
	return []Command{logsCommand(target, s.Service)}
}

// SQL dialects the database commands are written in.
const (
	dialectNone     = ""
	dialectPostgres = "postgres"
	dialectMySQL    = "mysql"
)

// sqlDialect reads db.system. An unnamed database keeps PostgreSQL, which is
// what every database was offered before the system was read; a named one
// this package has no catalogue for gets no SQL at all, because a statement
// that only errors costs the minutes it takes to see why. MariaDB answers to
// every MySQL statement below.
func sqlDialect(s Signals) string {
	switch strings.ToLower(s.DBSystem) {
	case "", "postgresql", "postgres":
		return dialectPostgres
	case "mysql", "mariadb":
		return dialectMySQL
	default:
		return dialectNone
	}
}

// dbPoolCommands are the four questions a saturated pool raises, in the order
// they narrow it down, asked in the database's own catalogue.
func dbPoolCommands(s Signals, target Target) []Command {
	var commands []Command
	switch sqlDialect(s) {
	case dialectPostgres:
		commands = postgresPoolCommands()
	case dialectMySQL:
		commands = mysqlPoolCommands()
	}
	return append(commands, logsCommand(target, s.Service))
}

func postgresPoolCommands() []Command {
	return []Command{
		{
			Label:       "Connections by state",
			Platform:    PlatformPostgres,
			Command:     "SELECT state, count(*) FROM pg_stat_activity GROUP BY state ORDER BY 2 DESC;",
			Safety:      SafetySafe,
			Explanation: "a pool full of idle-in-transaction connections is a leak rather than a capacity problem",
		},
		{
			Label:    "Longest running statements",
			Platform: PlatformPostgres,
			Command: "SELECT pid, now() - query_start AS duration, state, left(query, 120) AS query\n" +
				"FROM pg_stat_activity\nWHERE state <> 'idle'\nORDER BY duration DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "one statement holding a connection for minutes empties a pool on its own",
		},
		{
			Label:    "Transactions open longest",
			Platform: PlatformPostgres,
			Command: "SELECT pid, now() - xact_start AS transaction_age, state, left(query, 120) AS query\n" +
				"FROM pg_stat_activity\nWHERE xact_start IS NOT NULL\nORDER BY transaction_age DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "a transaction left open by an error path holds its connection until the timeout",
		},
		{
			Label:    "Blocking and blocked queries",
			Platform: PlatformPostgres,
			Command: "SELECT blocked.pid AS blocked_pid, blocking.pid AS blocking_pid,\n" +
				"       left(blocked.query, 80) AS blocked_query, left(blocking.query, 80) AS blocking_query\n" +
				"FROM pg_stat_activity blocked\n" +
				"JOIN pg_stat_activity blocking ON blocking.pid = ANY(pg_blocking_pids(blocked.pid));",
			Safety:      SafetySafe,
			Explanation: "a blocked query is slow without being expensive, which no plan will show",
		},
		{
			// Written down, graded, and never emitted. It ends transactions
			// that may be mid-write, which is a remediation somebody decides
			// on rather than a diagnostic a dashboard offers.
			Label:       "Terminate the blocking backend",
			Platform:    PlatformPostgres,
			Command:     "SELECT pg_terminate_backend(<pid>);",
			Safety:      SafetyDestructive,
			Explanation: "ends a transaction that may be mid-write",
		},
	}
}

// mysqlPoolCommands ask PostgreSQL's four questions of MySQL.
//
// information_schema.processlist rather than performance_schema.processlist:
// the second is newer and cheaper, but only MySQL 8.0.22 and later have it,
// and MariaDB has neither its name nor its columns. The idle-in-transaction
// connection PostgreSQL names in one state is a Sleep here with a row in
// innodb_trx, which is why the transactions are asked for separately.
func mysqlPoolCommands() []Command {
	return []Command{
		{
			Label:    "Connections by state",
			Platform: PlatformMySQL,
			Command: "SELECT command, state, count(*) AS connections\n" +
				"FROM information_schema.processlist\nGROUP BY command, state\nORDER BY connections DESC;",
			Safety:      SafetySafe,
			Explanation: "a pool full of Sleep connections that still hold a transaction is a leak rather than a capacity problem",
		},
		{
			Label:    "Longest running statements",
			Platform: PlatformMySQL,
			Command: "SELECT id, time AS seconds, state, left(info, 120) AS query\n" +
				"FROM information_schema.processlist\nWHERE command <> 'Sleep'\nORDER BY time DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "one statement holding a connection for minutes empties a pool on its own",
		},
		{
			Label:    "Transactions open longest",
			Platform: PlatformMySQL,
			Command: "SELECT trx_mysql_thread_id AS id, timediff(now(), trx_started) AS transaction_age,\n" +
				"       trx_state, left(trx_query, 120) AS query\n" +
				"FROM information_schema.innodb_trx\nORDER BY trx_started\nLIMIT 20;",
			Safety: SafetySafe,
			Explanation: "a transaction left open by an error path holds its connection until the timeout; " +
				"an empty query column is a connection doing nothing inside one",
		},
		{
			Label:    "Blocking and blocked queries",
			Platform: PlatformMySQL,
			Command: "SELECT waiting_pid, blocking_pid, left(waiting_query, 80) AS waiting_query,\n" +
				"       left(blocking_query, 80) AS blocking_query, wait_age\n" +
				"FROM sys.innodb_lock_waits;",
			Safety:      SafetySafe,
			Explanation: "needs the sys schema (MySQL 5.7 and later, MariaDB 10.6 and later); a blocked query is slow without being expensive",
		},
		{
			// Never emitted, for the reason pg_terminate_backend is not.
			Label:       "Kill the blocking connection",
			Platform:    PlatformMySQL,
			Command:     "KILL <id>;",
			Safety:      SafetyDestructive,
			Explanation: "rolls back a transaction that may be mid-write",
		},
	}
}

// planCommand asks for the plan of the statement that moved, when it is known.
//
// The statement arrives with its literals collapsed to ?, which no server
// will plan. Numbered as $1, $2… it is exactly what GENERIC_PLAN (PostgreSQL
// 16 and later) accepts, and GENERIC_PLAN plans without executing, so unlike
// ANALYZE it is safe on a primary. Without a statement it stays the template.
func planCommand(s Signals) Command {
	if s.Statement == "" {
		return Command{
			Label:       "Plan for the slow statement",
			Platform:    PlatformPostgres,
			Command:     "EXPLAIN (ANALYZE, BUFFERS) <the statement>;",
			Safety:      SafetyCaution,
			Explanation: "ANALYZE executes the statement, so run it against a read replica or a statement you know is read-only",
		}
	}
	return Command{
		Label:    "Plan for the slow statement",
		Platform: PlatformPostgres,
		Command:  "EXPLAIN (GENERIC_PLAN)\n" + numberPlaceholders(s.Statement) + ";",
		Safety:   SafetySafe,
		Explanation: "PostgreSQL 16 and later; plans without running it. On an older server, put the values " +
			"from a sample trace back and run EXPLAIN (ANALYZE, BUFFERS) on a replica",
	}
}

// mysqlPlanCommand is planCommand for MySQL, which has no generic plan: its
// EXPLAIN refuses a ?. The statement is still the most useful thing to hand
// over, so every driver's placeholder is written as ? — one mark for "a value
// from a sample trace goes here" — and the command is plain EXPLAIN, which
// plans without executing. EXPLAIN ANALYZE would run it, and is not offered.
func mysqlPlanCommand(s Signals) Command {
	statement := " <the statement>"
	explanation := "plans without running it; EXPLAIN ANALYZE would execute the statement"
	if s.Statement != "" {
		statement = "\n" + markPlaceholders(s.Statement)
		explanation = "put the values from a sample trace in place of each ? first — MySQL will not plan a placeholder; " +
			"plain EXPLAIN plans without running it"
	}
	return Command{
		Label:       "Plan for the slow statement",
		Platform:    PlatformMySQL,
		Command:     "EXPLAIN" + statement + ";",
		Safety:      SafetySafe,
		Explanation: explanation,
	}
}

// numberPlaceholders writes a statement's placeholders the way PostgreSQL
// numbers them — the same name is the same parameter.
func numberPlaceholders(statement string) string {
	return rewritePlaceholders(statement, func(n int) string { return fmt.Sprintf("$%d", n) })
}

// markPlaceholders writes every placeholder as ?, for a server that numbers
// nothing.
func markPlaceholders(statement string) string {
	return rewritePlaceholders(statement, func(int) string { return "?" })
}

// rewritePlaceholders finds a statement's placeholders and writes each one
// with mark. The shape arrives with ? for each collapsed literal, and the
// driver's own placeholders survive the collapsing: JDBC's and mysql2's ?,
// psycopg's and PyMySQL's %s and %(name)s — the same name is the same
// parameter — and $n already. %% is the Python drivers' literal percent sign.
// It works byte by byte: every character it looks for is ASCII, and the rest
// is copied through untouched.
func rewritePlaceholders(statement string, mark func(n int) string) string {
	var b strings.Builder
	n := 0
	named := map[string]int{}
	next := func() int { n++; return n }
	for i := 0; i < len(statement); i++ {
		c := statement[i]
		rest := statement[i:]
		switch {
		case c == '?':
			b.WriteString(mark(next()))
		case strings.HasPrefix(rest, "%%"):
			b.WriteByte('%')
			i++
		case strings.HasPrefix(rest, "%s"):
			b.WriteString(mark(next()))
			i++
		case strings.HasPrefix(rest, "%(") && strings.Contains(rest, ")s"):
			end := strings.Index(rest, ")s")
			name := rest[2:end]
			k, ok := named[name]
			if !ok {
				k = next()
				named[name] = k
			}
			b.WriteString(mark(k))
			i += end + 1
		default:
			b.WriteByte(c)
		}
	}
	return strings.TrimSuffix(strings.TrimSpace(b.String()), ";")
}

func slowQueryCommands(s Signals, target Target) []Command {
	switch sqlDialect(s) {
	case dialectPostgres:
		return postgresSlowQueryCommands(s)
	case dialectMySQL:
		return mysqlSlowQueryCommands(s)
	default:
		return nil
	}
}

func postgresSlowQueryCommands(s Signals) []Command {
	return []Command{
		{
			Label:    "Slowest statements by total time",
			Platform: PlatformPostgres,
			Command: "SELECT calls, round(mean_exec_time::numeric, 2) AS mean_ms,\n" +
				"       round(total_exec_time::numeric, 2) AS total_ms, left(query, 120) AS query\n" +
				"FROM pg_stat_statements\nORDER BY total_exec_time DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "requires pg_stat_statements; the top row is usually the whole regression",
		},
		planCommand(s),
		{
			Label:    "Table statistics and last analyze",
			Platform: PlatformPostgres,
			Command: "SELECT relname, n_live_tup, n_dead_tup, last_analyze, last_autoanalyze\n" +
				"FROM pg_stat_user_tables\nORDER BY n_dead_tup DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "a plan that stopped using an index usually follows statistics that stopped being collected",
		},
	}
}

// mysqlSlowQueryCommands are the same three: what costs the most, its plan,
// and how old the statistics behind that plan are. The digest summary is
// MySQL's pg_stat_statements; its timers count picoseconds, hence the 1e9.
func mysqlSlowQueryCommands(s Signals) []Command {
	return []Command{
		{
			Label:    "Slowest statements by total time",
			Platform: PlatformMySQL,
			Command: "SELECT count_star AS calls, round(avg_timer_wait / 1e9, 2) AS mean_ms,\n" +
				"       round(sum_timer_wait / 1e9, 2) AS total_ms, left(digest_text, 120) AS query\n" +
				"FROM performance_schema.events_statements_summary_by_digest\n" +
				"ORDER BY sum_timer_wait DESC\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "requires performance_schema, on by default in MySQL and off in MariaDB; the top row is usually the whole regression",
		},
		mysqlPlanCommand(s),
		{
			Label:    "Table statistics and last analyze",
			Platform: PlatformMySQL,
			Command: "SELECT database_name, table_name, n_rows, last_update\n" +
				"FROM mysql.innodb_table_stats\nORDER BY last_update\nLIMIT 20;",
			Safety:      SafetySafe,
			Explanation: "oldest first; a plan that stopped using an index usually follows statistics that stopped being refreshed",
		},
	}
}

func cacheCommands(s Signals, target Target) []Command {
	return []Command{
		{
			Label:       "Cache statistics",
			Platform:    PlatformRedis,
			Command:     "redis-cli --no-auth-warning INFO stats",
			Safety:      SafetySafe,
			Explanation: "keyspace hits and misses, evictions and rejected connections",
		},
		{
			Label:       "Memory and eviction policy",
			Platform:    PlatformRedis,
			Command:     "redis-cli --no-auth-warning INFO memory",
			Safety:      SafetySafe,
			Explanation: "an evicting cache is a cache that has become a slow proxy to the origin",
		},
		{
			Label:       "Slow command log",
			Platform:    PlatformRedis,
			Command:     "redis-cli --no-auth-warning SLOWLOG GET 20",
			Safety:      SafetySafe,
			Explanation: "one O(n) command against a large key blocks a single-threaded cache entirely",
		},
		{
			Label:       "Latency sample",
			Platform:    PlatformRedis,
			Command:     "redis-cli --no-auth-warning --latency-history -i 5",
			Safety:      SafetySafe,
			Explanation: "runs until interrupted; five-second latency samples",
		},
		{
			Label:       "Flush the cache",
			Platform:    PlatformRedis,
			Command:     "redis-cli FLUSHALL",
			Safety:      SafetyDestructive,
			Explanation: "moves the entire load to the origin at once",
		},
	}
}

func kafkaCommands(s Signals, target Target) []Command {
	broker := target.Broker
	if broker == "" {
		broker = "<broker>:9092"
	}
	group := target.Group
	if group == "" {
		group = "<consumer-group>"
	}
	return []Command{
		{
			Label:       "Consumer group lag per partition",
			Platform:    PlatformKafka,
			Command:     fmt.Sprintf("kafka-consumer-groups.sh --bootstrap-server %s --describe --group %s", broker, group),
			Safety:      SafetySafe,
			Explanation: "lag on one partition is a hot key; lag on all of them is a slow consumer",
		},
		{
			Label:       "Group state and members",
			Platform:    PlatformKafka,
			Command:     fmt.Sprintf("kafka-consumer-groups.sh --bootstrap-server %s --describe --group %s --state --members", broker, group),
			Safety:      SafetySafe,
			Explanation: "a group that is rebalancing repeatedly consumes nothing between rebalances",
		},
		{
			Label:       "Reset the consumer offsets",
			Platform:    PlatformKafka,
			Command:     fmt.Sprintf("kafka-consumer-groups.sh --bootstrap-server %s --group %s --reset-offsets --to-latest --execute --all-topics", broker, group),
			Safety:      SafetyDestructive,
			Explanation: "skips every unprocessed message",
		},
		logsCommand(target, s.Service),
	}
}

// queueCommands picks the broker's CLI. "A broker is lagging" is one
// diagnosis and two entirely different sets of instructions, and an operator
// handed the wrong one loses the minutes it takes to work out why nothing is
// installed.
func queueCommands(s Signals, target Target) []Command {
	if strings.Contains(strings.ToLower(s.MessagingSystem), "rabbit") {
		return rabbitCommands(s, target)
	}
	return kafkaCommands(s, target)
}

func rabbitCommands(s Signals, target Target) []Command {
	queue := s.Dependency
	if queue == "" {
		queue = "<queue>"
	}
	return []Command{
		{
			Label:       "Queue depth and consumer count",
			Platform:    PlatformRabbitMQ,
			Command:     "rabbitmqctl list_queues name messages messages_ready messages_unacknowledged consumers",
			Safety:      SafetySafe,
			Explanation: "a queue with messages and no consumers is a consumer that died rather than a slow one",
		},
		{
			Label:       "Consumers on the lagging queue",
			Platform:    PlatformRabbitMQ,
			Command:     fmt.Sprintf("rabbitmqctl list_consumers | grep %s", queue),
			Safety:      SafetySafe,
			Explanation: "prefetch of one on a slow handler caps throughput regardless of how many consumers there are",
		},
		{
			Label:       "Unacknowledged messages per channel",
			Platform:    PlatformRabbitMQ,
			Command:     "rabbitmqctl list_channels name messages_unacknowledged prefetch_count",
			Safety:      SafetySafe,
			Explanation: "messages held unacknowledged are being processed slowly, not lost",
		},
		{
			Label:       "Memory and disk alarms",
			Platform:    PlatformRabbitMQ,
			Command:     "rabbitmqctl status | grep -A5 alarms",
			Safety:      SafetySafe,
			Explanation: "a broker in an alarm state blocks its publishers, which looks like a slow producer",
		},
		{
			Label:       "Purge the queue",
			Platform:    PlatformRabbitMQ,
			Command:     fmt.Sprintf("rabbitmqctl purge_queue %s", queue),
			Safety:      SafetyDestructive,
			Explanation: "discards every unprocessed message",
		},
		logsCommand(target, s.Service),
	}
}

// deployCommands are the two questions a suspected regression asks: what
// exactly changed, and how is it undone.
func deployCommands(s Signals, target Target) []Command {
	previous := s.DeploymentPrevious
	if previous == "" {
		previous = "<previous-version>"
	}
	commands := []Command{}

	if s.DeploymentCommit != "" {
		commands = append(commands,
			Command{
				Label:       "What the deployed commit changed",
				Platform:    PlatformGit,
				Command:     fmt.Sprintf("git show --stat %s", s.DeploymentCommit),
				Safety:      SafetySafe,
				Explanation: "the file list is usually enough to tell whether the failing path was touched",
			},
			Command{
				Label:       "Diff against the version that was working",
				Platform:    PlatformGit,
				Command:     fmt.Sprintf("git diff %s..%s", previous, s.DeploymentCommit),
				Safety:      SafetySafe,
				Explanation: "a changed timeout, pool size or retry budget is visible here and nowhere in the telemetry",
			})
	} else {
		commands = append(commands, Command{
			Label:       "Diff the two versions",
			Platform:    PlatformGit,
			Command:     fmt.Sprintf("git diff %s..%s", previous, versionOr(s)),
			Safety:      SafetySafe,
			Explanation: "the change is the hypothesis; this is what it actually was",
		})
	}

	switch target.Platform {
	case PlatformKubernetes:
		commands = append(commands,
			Command{
				Label:    "Rollout history",
				Platform: PlatformKubernetes,
				Command: fmt.Sprintf("kubectl rollout history deployment/%s -n %s",
					serviceRef(target, s.Service), namespaceOr(target)),
				Safety:      SafetySafe,
				Explanation: "confirms the deploy landed when the telemetry says it did",
			},
			Command{
				Label:    "Roll back to the previous revision",
				Platform: PlatformKubernetes,
				Command: fmt.Sprintf("kubectl rollout undo deployment/%s -n %s",
					serviceRef(target, s.Service), namespaceOr(target)),
				Safety:      SafetyDestructive,
				Explanation: "replaces the running version without confirming the diagnosis first",
			})
	default:
		compose := "docker compose"
		if target.Project != "" {
			compose += " -p " + target.Project
		}
		commands = append(commands, Command{
			Label:       "Running image and its version",
			Platform:    PlatformDocker,
			Command:     fmt.Sprintf("%s images %s", compose, serviceRef(target, s.Service)),
			Safety:      SafetySafe,
			Explanation: "confirms which build is actually running, which is not always the one that was deployed",
		})
	}

	return append(commands, logsCommand(target, s.Service))
}

func versionOr(s Signals) string {
	if s.DeploymentVersion == "" {
		return "<deployed-version>"
	}
	return s.DeploymentVersion
}

func dependencyCommands(s Signals, target Target) []Command {
	return []Command{
		logsCommand(target, s.Service),
		logsCommand(target, s.Dependency),
	}
}

func connectivityCommands(s Signals, target Target) []Command {
	dependency := s.Dependency
	if dependency == "" {
		dependency = "<dependency>"
	}
	// The host without a port, for the DNS lookup.
	host := dependency
	if idx := strings.IndexByte(host, ':'); idx > 0 {
		host = host[:idx]
	}

	commands := []Command{
		{
			Label:       "Resolve the dependency's address",
			Platform:    PlatformShell,
			Command:     fmt.Sprintf("getent hosts %s", host),
			Safety:      SafetySafe,
			Explanation: "a stale record sends every connection to an address nothing is listening on",
		},
		{
			Label:       "Open a connection to it",
			Platform:    PlatformShell,
			Command:     fmt.Sprintf("timeout 5 bash -c '</dev/tcp/%s/<port>' && echo open || echo refused", host),
			Safety:      SafetySafe,
			Explanation: "separates a refused connection from a slow one without sending a request",
		},
	}
	switch target.Platform {
	case PlatformKubernetes:
		commands = append(commands, Command{
			Label:       "Endpoints behind the service",
			Platform:    PlatformKubernetes,
			Command:     fmt.Sprintf("kubectl get endpoints -n %s %s -o wide", namespaceOr(target), host),
			Safety:      SafetySafe,
			Explanation: "an empty endpoint list is a service with no healthy pods behind it",
		}, Command{
			Label:       "Restart counts and last states",
			Platform:    PlatformKubernetes,
			Command:     fmt.Sprintf("kubectl get pods -n %s -l app.kubernetes.io/name=%s -o wide", namespaceOr(target), host),
			Safety:      SafetySafe,
			Explanation: "a pod restarting in a loop refuses connections between restarts",
		})
	default:
		commands = append(commands, Command{
			Label:       "Container state",
			Platform:    PlatformDocker,
			Command:     "docker compose ps",
			Safety:      SafetySafe,
			Explanation: "a container restarting in a loop refuses connections between restarts",
		})
	}
	return commands
}

func resourceCommands(s Signals, target Target) []Command {
	switch target.Platform {
	case PlatformKubernetes:
		return []Command{
			{
				Label:       "Resource usage by pod",
				Platform:    PlatformKubernetes,
				Command:     fmt.Sprintf("kubectl top pods -n %s --sort-by=memory", namespaceOr(target)),
				Safety:      SafetySafe,
				Explanation: "requires metrics-server",
			},
			{
				Label:       "Limits, requests and last termination reason",
				Platform:    PlatformKubernetes,
				Command:     fmt.Sprintf("kubectl describe pod -n %s -l app.kubernetes.io/name=%s", namespaceOr(target), serviceRef(target, s.Service)),
				Safety:      SafetySafe,
				Explanation: "the last state says whether the out-of-memory killer has been involved",
			},
			logsCommand(target, s.Service),
		}
	default:
		return []Command{
			{
				Label:       "Container resource usage",
				Platform:    PlatformDocker,
				Command:     "docker stats --no-stream",
				Safety:      SafetySafe,
				Explanation: "one snapshot of CPU, memory and I/O per container",
			},
			{
				Label:       "Filesystem usage",
				Platform:    PlatformShell,
				Command:     "df -h && du -xh --max-depth=1 / 2>/dev/null | sort -rh | head -20",
				Safety:      SafetySafe,
				Explanation: "what is full, and what is filling it",
			},
			logsCommand(target, s.Service),
		}
	}
}

// throttlingCommands read the quota and the kernel's throttling counters for
// the service's container. cgroup v2 names the file cpu.stat; v1 kept it under
// the cpu controller, and the fallback covers a host still on it.
func throttlingCommands(s Signals, target Target) []Command {
	switch target.Platform {
	case PlatformKubernetes:
		return resourceCommands(s, target)
	}
	compose := "docker compose"
	if target.Project != "" {
		compose += " -p " + target.Project
	}
	service := serviceRef(target, s.Service)
	return []Command{
		{
			Label:    "Throttling counters",
			Platform: PlatformDocker,
			Command: fmt.Sprintf("%s exec %s sh -c 'cat /sys/fs/cgroup/cpu.stat 2>/dev/null || cat /sys/fs/cgroup/cpu/cpu.stat'",
				compose, service),
			Safety:      SafetySafe,
			Explanation: "nr_throttled over nr_periods is the share of periods the quota stalled; run it twice and compare",
		},
		{
			Label:    "The quota",
			Platform: PlatformDocker,
			Command: fmt.Sprintf("docker inspect --format '{{.HostConfig.NanoCpus}} {{.HostConfig.CpuQuota}} {{.HostConfig.CpuPeriod}}' $(%s ps -q %s)",
				compose, service),
			Safety:      SafetySafe,
			Explanation: "NanoCpus is --cpus in billionths; a quota over a period is the older way of saying the same",
		},
		{
			Label:       "Container resource usage",
			Platform:    PlatformDocker,
			Command:     "docker stats --no-stream",
			Safety:      SafetySafe,
			Explanation: "one snapshot of CPU, memory and I/O per container",
		},
		logsCommand(target, s.Service),
	}
}
