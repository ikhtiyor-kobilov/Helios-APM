package playbook

import (
	"fmt"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func matched(books []Playbook, id string) (Playbook, bool) {
	for _, b := range books {
		if b.ID == id {
			return b, true
		}
	}
	return Playbook{}, false
}

func TestRegistryCoversTheSpecsList(t *testing.T) {
	want := []string{
		DBPoolExhaustion, DependencyTimeout, CacheLatency, QueueLag, HTTP5xxSpike,
		ConnectionRefused, HighP99Latency, MemoryPressure, CPUSaturation, CPUThrottling,
		DiskPressure, RetryStorm, SlowQuery, DeployRegression, QueryAmplification,
	}
	have := map[string]bool{}
	for _, id := range IDs() {
		have[id] = true
	}
	for _, id := range want {
		if !have[id] {
			t.Errorf("no playbook for %s", id)
		}
	}
}

// The pattern the spec opens with: pool above 95%, requests waiting, and the
// database itself is not slow.
func TestPoolExhaustionMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 1.0, WaitingConnections: 27,
		EventCounts:  map[model.EventType]int{model.EventPoolExhaustion: 3},
		LatencyRatio: 1.1,
	}, Target{Platform: PlatformDocker})

	book, ok := matched(books, DBPoolExhaustion)
	if !ok {
		t.Fatalf("pool exhaustion did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f with every condition met", book.Confidence)
	}
	if len(book.Diagnostics) < 5 {
		t.Fatalf("%d diagnostic steps, want the five the spec lists", len(book.Diagnostics))
	}
	if book.Diagnostics[0].Order != 1 {
		t.Fatal("steps are not numbered")
	}
	if books[0].ID != DBPoolExhaustion {
		t.Fatalf("best match is %s", books[0].ID)
	}
}

// The discriminator that matters: a pool full because every query is slow is a
// slow-query problem, and the fix is in the other playbook.
func TestPoolExhaustionYieldsToSlowQueries(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 0.6, WaitingConnections: 0,
		LatencyRatio: 6, SlowQueries: 12,
		EventCounts: map[model.EventType]int{model.EventDBSlowQuery: 12},
	}, Target{})

	if _, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatal("pool exhaustion matched with an unsaturated pool")
	}
	if book, ok := matched(books, SlowQuery); !ok || book.Confidence < 0.9 {
		t.Fatalf("slow query did not match cleanly: %#v", books)
	}
}

func TestDependencyTimeoutMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", ConnectionType: "http",
		LatencyRatio: 8, P99NS: 2_900_000_000, TimeoutNS: 2_000_000_000,
		EventCounts: map[model.EventType]int{model.EventTimeout: 40},
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})

	book, ok := matched(books, DependencyTimeout)
	if !ok {
		t.Fatalf("dependency timeout did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f", book.Confidence)
	}
	var mentionsTimeoutConfig bool
	for _, step := range book.Diagnostics {
		if strings.Contains(strings.ToLower(step.Action), "timeout configuration") {
			mentionsTimeoutConfig = true
		}
	}
	if !mentionsTimeoutConfig {
		t.Fatal("the timeout playbook does not mention the timeout configuration")
	}
}

// Refused connections fail immediately: the latency does not rise at all,
// which is what separates them from a timeout.
func TestConnectionRefusedMatchesOnFlatLatency(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", LatencyRatio: 1.0,
		EventCounts: map[model.EventType]int{model.EventDependencyFailure: 30},
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})

	if _, ok := matched(books, ConnectionRefused); !ok {
		t.Fatalf("connection refused did not match: %#v", books)
	}
	if _, ok := matched(books, DependencyTimeout); ok {
		t.Fatal("a timeout playbook matched a failure with no latency increase")
	}
}

func TestRetryStormMatches(t *testing.T) {
	books := Match(Signals{
		Service: "gateway", Dependency: "order",
		RetryRatio: 2.4, ErrorRate: 0.2, BaselineErrorRate: 0.004,
		EventCounts: map[model.EventType]int{model.EventTimeout: 100},
	}, Target{})
	if book, ok := matched(books, RetryStorm); !ok || book.Confidence != 1 {
		t.Fatalf("retry storm did not match: %#v", books)
	}
}

// A pattern that barely matched is a guess, and a wrong playbook costs more
// time than no playbook.
func TestMatchDropsWeakMatches(t *testing.T) {
	books := Match(Signals{Service: "order", PoolUtilisation: 0.96}, Target{})
	if book, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatalf("a single matched condition produced a playbook at %.2f", book.Confidence)
	}
}

func TestMatchOfNothing(t *testing.T) {
	if books := Match(Signals{}, Target{}); len(books) != 0 {
		t.Fatalf("empty signals produced %#v", books)
	}
}

// The guarantee, not the convention: a destructive command never leaves this
// package, whatever a caller asks for.
func TestNoDestructiveCommandIsEverEmitted(t *testing.T) {
	inputs := []Signals{
		{PoolUtilisation: 1, WaitingConnections: 5, EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1}, LatencyRatio: 1},
		{ConnectionType: "cache", LatencyRatio: 4, CacheHitRatio: 0.4, EventCounts: map[model.EventType]int{model.EventCacheFailure: 2}},
		{ConnectionType: "messaging", QueueLagSeconds: 300, EventCounts: map[model.EventType]int{model.EventQueueLag: 4}},
	}
	for _, platform := range []string{PlatformDocker, PlatformKubernetes, ""} {
		for _, signals := range inputs {
			for _, book := range Match(signals, Target{Platform: platform}) {
				for _, command := range book.Commands {
					if command.Safety == SafetyDestructive {
						t.Fatalf("%s offered a destructive command: %q", book.ID, command.Command)
					}
					if command.Safety == "" {
						t.Fatalf("%s offered an ungraded command: %q", book.ID, command.Command)
					}
				}
			}
		}
	}
}

// The destructive commands exist in the source so the list of what must never
// be offered is reviewable; safeOnly is what keeps them in.
func TestSafeOnlyDropsThemAtTheBoundary(t *testing.T) {
	raw := dbPoolCommands(Signals{Service: "order"}, Target{})
	var found bool
	for _, c := range raw {
		if c.Safety == SafetyDestructive {
			found = true
		}
	}
	if !found {
		t.Skip("the pool playbook no longer lists a destructive command")
	}
	for _, c := range safeOnly(raw) {
		if c.Safety == SafetyDestructive {
			t.Fatal("safeOnly let one through")
		}
	}
}

func TestCommandsFollowThePlatform(t *testing.T) {
	k8s := Match(Signals{
		Service: "order", CPU: 0.94, LatencyRatio: 2,
	}, Target{Platform: PlatformKubernetes, Namespace: "prod"})
	book, ok := matched(k8s, CPUSaturation)
	if !ok {
		t.Fatalf("cpu saturation did not match: %#v", k8s)
	}
	var sawKubectl bool
	for _, c := range book.Commands {
		if strings.HasPrefix(c.Command, "kubectl") {
			sawKubectl = true
		}
		if strings.HasPrefix(c.Command, "docker") {
			t.Fatalf("a docker command was offered to a Kubernetes deployment: %q", c.Command)
		}
		if !strings.Contains(c.Command, "prod") && strings.HasPrefix(c.Command, "kubectl") && strings.Contains(c.Command, "-n ") {
			t.Fatalf("the namespace was not substituted: %q", c.Command)
		}
	}
	if !sawKubectl {
		t.Fatal("no kubectl command was generated for a Kubernetes deployment")
	}

	compose := Match(Signals{Service: "order", CPU: 0.94, LatencyRatio: 2}, Target{Platform: PlatformDocker, Project: "helios"})
	book, _ = matched(compose, CPUSaturation)
	var sawCompose bool
	for _, c := range book.Commands {
		if strings.Contains(c.Command, "docker") {
			sawCompose = true
		}
	}
	if !sawCompose {
		t.Fatal("no docker command was generated for a compose deployment")
	}
}

func TestEveryCommandExplainsItself(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 1, WaitingConnections: 12, LatencyRatio: 1,
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1},
	}, Target{Platform: PlatformDocker})
	for _, book := range books {
		for _, c := range book.Commands {
			if c.Label == "" || c.Explanation == "" {
				t.Fatalf("%s offered an unexplained command: %#v", book.ID, c)
			}
		}
	}
}

func TestDescribe(t *testing.T) {
	books := Match(Signals{
		PoolUtilisation: 1, WaitingConnections: 3, LatencyRatio: 1,
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1},
	}, Target{})
	if got := Describe(books[0]); !strings.Contains(got, "%") {
		t.Fatalf("Describe() = %q, want the matched fraction in it", got)
	}
}

// The regression pattern. What makes it one is the ordering: a deploy landed,
// and then the numbers moved. The same numbers with the deploy afterwards are
// an outage that a deploy happened to follow.
func TestDeploymentRegressionMatches(t *testing.T) {
	signals := Signals{
		Service: "order", Environment: "production",
		DeploymentRelated: true, DeploymentLeadSeconds: 120,
		DeploymentVersion: "v2.8.1", DeploymentPrevious: "v2.8.0",
		DeploymentCommit: "abc123def456",
		ErrorRate:        0.09, BaselineErrorRate: 0.003, LatencyRatio: 4.2,
		EventCounts: map[model.EventType]int{model.EventError: 1800},
	}
	book, ok := matched(Match(signals, Target{Platform: PlatformKubernetes, Namespace: "shop"}), DeployRegression)
	if !ok {
		t.Fatalf("deployment regression did not match: %#v", Match(signals, Target{}))
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f with every condition met: %v", book.Confidence, book.Matched)
	}

	// The generated commands have to name the two versions being compared, or
	// the operator has to go and find them again under pressure.
	var joined string
	for _, c := range book.Commands {
		joined += c.Command + "\n"
		if c.Safety == SafetyDestructive {
			t.Fatalf("a destructive command escaped the filter: %q", c.Command)
		}
	}
	for _, want := range []string{"v2.8.0", "abc123def456"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the commands do not mention %q:\n%s", want, joined)
		}
	}
}

// A deploy that landed after the failure started cannot have caused it. This
// is the negative case the spec asks for by name.
func TestDeploymentAfterTheFailureIsNotARegression(t *testing.T) {
	signals := Signals{
		Service: "order", DeploymentRelated: true, DeploymentLeadSeconds: -90,
		ErrorRate: 0.09, BaselineErrorRate: 0.003, LatencyRatio: 4.2,
		EventCounts: map[model.EventType]int{model.EventError: 1800},
	}
	if _, ok := matched(Match(signals, Target{}), DeployRegression); ok {
		t.Fatal("a deploy that followed the failure was called a regression")
	}
}

// A broker is a broker until you have to type a command at it. Kafka and
// RabbitMQ share the diagnosis and not one instruction.
func TestQueueLagPicksTheBrokersCLI(t *testing.T) {
	base := Signals{
		Service: "order", Dependency: "rabbit", ConnectionType: "messaging",
		QueueLagSeconds: 320,
		EventCounts:     map[model.EventType]int{model.EventQueueLag: 4},
	}

	rabbit, ok := matched(Match(base, Target{Platform: PlatformDocker}), QueueLag)
	if !ok {
		t.Fatal("queue lag did not match for a RabbitMQ dependency")
	}
	base.MessagingSystem = "rabbitmq"
	rabbit, ok = matched(Match(base, Target{Platform: PlatformDocker}), QueueLag)
	if !ok {
		t.Fatal("queue lag did not match once the broker was named")
	}
	var rabbitCommands string
	for _, c := range rabbit.Commands {
		rabbitCommands += c.Command + "\n"
	}
	if !strings.Contains(rabbitCommands, "rabbitmqctl") {
		t.Errorf("a RabbitMQ dependency produced no rabbitmqctl command:\n%s", rabbitCommands)
	}
	if strings.Contains(rabbitCommands, "kafka-consumer-groups") {
		t.Errorf("a RabbitMQ dependency produced Kafka commands:\n%s", rabbitCommands)
	}

	base.MessagingSystem = "kafka"
	kafka, _ := matched(Match(base, Target{Platform: PlatformDocker}), QueueLag)
	var kafkaCommandText string
	for _, c := range kafka.Commands {
		kafkaCommandText += c.Command + "\n"
	}
	if !strings.Contains(kafkaCommandText, "kafka-consumer-groups") {
		t.Errorf("a Kafka dependency produced no Kafka commands:\n%s", kafkaCommandText)
	}
}

func slowQuerySignals() Signals {
	return Signals{
		Service: "payment", Dependency: "postgres", ConnectionType: "db", DBSystem: "postgresql",
		LatencyRatio: 6, SlowQueries: 1,
		EventCounts: map[model.EventType]int{model.EventDBSlowQuery: 1},
	}
}

func commandLabeled(book Playbook, label string) (Command, bool) {
	for _, c := range book.Commands {
		if c.Label == label {
			return c, true
		}
	}
	return Command{}, false
}

// With the statement known, the plan is asked for that statement — and asked
// in the form that plans without running it, which is safe on a primary.
func TestSlowQueryPlansTheStatementItWasGiven(t *testing.T) {
	s := slowQuerySignals()
	s.Statement = "SELECT * FROM payments WHERE order_id = ? AND state = ?"

	book, ok := matched(Match(s, Target{}), SlowQuery)
	if !ok {
		t.Fatal("slow query did not match")
	}
	plan, ok := commandLabeled(book, "Plan for the slow statement")
	if !ok {
		t.Fatalf("no plan command: %#v", book.Commands)
	}
	want := "EXPLAIN (GENERIC_PLAN)\nSELECT * FROM payments WHERE order_id = $1 AND state = $2;"
	if plan.Command != want || plan.Safety != SafetySafe {
		t.Fatalf("plan = %q (%s), want %q (safe)", plan.Command, plan.Safety, want)
	}
}

// Without one it stays the template it was, and says what goes in it.
func TestSlowQueryWithoutAStatementKeepsTheTemplate(t *testing.T) {
	book, ok := matched(Match(slowQuerySignals(), Target{}), SlowQuery)
	if !ok {
		t.Fatal("slow query did not match")
	}
	plan, _ := commandLabeled(book, "Plan for the slow statement")
	if !strings.Contains(plan.Command, "<the statement>") || plan.Safety != SafetyCaution {
		t.Fatalf("plan = %q (%s), want the ANALYZE template", plan.Command, plan.Safety)
	}
}

// An N+1 repeats a call inside one trace exactly as a retry does, and the fix
// is the opposite: fetch together, not back off. With the statement known to
// be made fifteen times per request, it is the amplification playbook, and
// the retry storm is not offered.
func TestAnAmplifiedStatementIsNotARetryStorm(t *testing.T) {
	s := slowQuerySignals()
	s.RetryRatio = 14
	s.LatencyRatio = 3
	s.AmplifiedStatement = "SELECT * FROM order_lines WHERE order_id = ?"
	s.EventCounts[model.EventTimeout] = 3

	books := Match(s, Target{})
	if _, ok := matched(books, RetryStorm); ok {
		t.Errorf("retry storm offered for an N+1: %v", books)
	}
	book, ok := matched(books, QueryAmplification)
	if !ok {
		t.Fatalf("query amplification did not match: %v", books)
	}
	if len(book.Remediation) == 0 {
		t.Error("the amplification playbook says nothing about how to fix it")
	}
}

// Without an amplified statement nothing suggests one.
func TestQueryAmplificationNeedsAnAmplifiedStatement(t *testing.T) {
	if _, ok := matched(Match(slowQuerySignals(), Target{}), QueryAmplification); ok {
		t.Error("query amplification matched with no amplified statement")
	}
}

// At equal confidence a playbook about a cause comes before one about a
// symptom. "p99 is high, diff the slow requests" is true of every latency
// incident; "this statement got slower, here is its plan" is the answer, and
// the incident page shows the first playbook as what to do.
func TestACauseOutranksASymptomAtEqualConfidence(t *testing.T) {
	s := slowQuerySignals()
	s.EventCounts[model.EventMetricAnomaly] = 1

	books := Match(s, Target{})
	if _, ok := matched(books, HighP99Latency); !ok {
		t.Fatalf("the symptom playbook did not match, so this proves nothing: %v", books)
	}
	if books[0].ID != SlowQuery {
		t.Fatalf("first playbook = %s, want %s: %v", books[0].ID, SlowQuery, playbookOrder(books))
	}
}

func playbookOrder(books []Playbook) []string {
	out := make([]string, 0, len(books))
	for _, b := range books {
		out = append(out, fmt.Sprintf("%s %.2f", b.ID, b.Confidence))
	}
	return out
}

// Drivers write their own placeholders into db.statement: psycopg's %s and
// %(name)s, JDBC's ?, and PostgreSQL's own $1. Each becomes $n; a statement
// already numbered is left as it is, and %% is a literal percent sign.
func TestNumberPlaceholdersReadsEveryDriversStyle(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM t WHERE a = ? AND b = ?":             "SELECT * FROM t WHERE a = $1 AND b = $2",
		"SELECT * FROM t WHERE a = %s AND b = %s":           "SELECT * FROM t WHERE a = $1 AND b = $2",
		"SELECT * FROM t WHERE a = %(sku)s AND b = %(sku)s": "SELECT * FROM t WHERE a = $1 AND b = $1",
		"SELECT * FROM t WHERE a = $1 AND b = $2":           "SELECT * FROM t WHERE a = $1 AND b = $2",
		"SELECT * FROM t WHERE a LIKE 'x%%' AND b = %s;":    "SELECT * FROM t WHERE a LIKE 'x%' AND b = $1",
	}
	for in, want := range cases {
		if got := numberPlaceholders(in); got != want {
			t.Errorf("numberPlaceholders(%q) = %q, want %q", in, got, want)
		}
	}
}

func poolSignals(system string) Signals {
	return Signals{
		Service: "order", Dependency: "orders-db", ConnectionType: "db", DBSystem: system,
		PoolUtilisation: 1, WaitingConnections: 12, LatencyRatio: 1,
		EventCounts: map[model.EventType]int{model.EventPoolExhaustion: 1},
	}
}

func commandText(book Playbook) string {
	var b strings.Builder
	for _, c := range book.Commands {
		b.WriteString(c.Platform + ": " + c.Command + "\n")
	}
	return b.String()
}

// A MySQL has no pg_stat_activity. The pool and the slow-query playbooks ask
// it the same questions in its own catalogue, and not one PostgreSQL view
// reaches an operator who would only get an error back from it. MariaDB
// answers to the same statements.
func TestMySQLIsAskedInItsOwnDialect(t *testing.T) {
	for _, system := range []string{"mysql", "mariadb", "MySQL"} {
		pool, ok := matched(Match(poolSignals(system), Target{}), DBPoolExhaustion)
		if !ok {
			t.Fatalf("%s: pool exhaustion did not match", system)
		}
		s := slowQuerySignals()
		s.DBSystem = system
		slow, ok := matched(Match(s, Target{}), SlowQuery)
		if !ok {
			t.Fatalf("%s: slow query did not match", system)
		}
		for _, book := range []Playbook{pool, slow} {
			text := commandText(book)
			if strings.Contains(text, "pg_") || strings.Contains(text, PlatformPostgres+":") {
				t.Errorf("%s %s offered PostgreSQL:\n%s", system, book.ID, text)
			}
			if !strings.Contains(text, PlatformMySQL+":") {
				t.Errorf("%s %s offered no MySQL command:\n%s", system, book.ID, text)
			}
		}
		if text := commandText(pool); !strings.Contains(text, "information_schema.innodb_trx") {
			t.Errorf("%s: the pool playbook does not ask for open transactions:\n%s", system, text)
		}
		if text := commandText(slow); !strings.Contains(text, "events_statements_summary_by_digest") {
			t.Errorf("%s: the slow-query playbook does not rank the statements:\n%s", system, text)
		}
	}
}

// MySQL has no generic plan: EXPLAIN will not take a ?. What it is given is
// the statement with every driver's placeholder written as ?, so each one is
// visibly the place a value from a sample trace goes — and plain EXPLAIN,
// which plans without executing, never EXPLAIN ANALYZE, which executes.
func TestMySQLPlanMarksWhereTheValuesGo(t *testing.T) {
	s := slowQuerySignals()
	s.DBSystem = "mysql"
	s.Statement = "SELECT * FROM payments WHERE order_id = %s AND state = %(state)s;"

	book, _ := matched(Match(s, Target{}), SlowQuery)
	plan, ok := commandLabeled(book, "Plan for the slow statement")
	if !ok {
		t.Fatalf("no plan command:\n%s", commandText(book))
	}
	want := "EXPLAIN\nSELECT * FROM payments WHERE order_id = ? AND state = ?;"
	if plan.Command != want || plan.Safety != SafetySafe || plan.Platform != PlatformMySQL {
		t.Fatalf("plan = %q (%s, %s), want %q (safe, mysql)", plan.Command, plan.Safety, plan.Platform, want)
	}
	if !strings.Contains(plan.Explanation, "sample trace") {
		t.Errorf("the plan does not say where the values come from: %q", plan.Explanation)
	}

	s.Statement = ""
	book, _ = matched(Match(s, Target{}), SlowQuery)
	plan, _ = commandLabeled(book, "Plan for the slow statement")
	if plan.Command != "EXPLAIN <the statement>;" || strings.Contains(plan.Command, "ANALYZE") {
		t.Fatalf("template plan = %q", plan.Command)
	}
}

// A database this package has no dialect for gets no SQL at all rather than
// PostgreSQL's: a wrong command costs the minutes it takes to see why it
// fails. An unnamed one keeps PostgreSQL, which is what it always had.
func TestAnUnknownDialectIsOfferedNoSQL(t *testing.T) {
	pool, ok := matched(Match(poolSignals("mssql"), Target{}), DBPoolExhaustion)
	if !ok {
		t.Fatal("pool exhaustion did not match")
	}
	for _, c := range pool.Commands {
		if c.Platform == PlatformPostgres || c.Platform == PlatformMySQL {
			t.Errorf("mssql was offered %s: %q", c.Platform, c.Command)
		}
	}
	if len(pool.Commands) == 0 {
		t.Error("mssql lost the logs command too")
	}

	unnamed, _ := matched(Match(poolSignals(""), Target{}), DBPoolExhaustion)
	if !strings.Contains(commandText(unnamed), "pg_stat_activity") {
		t.Errorf("an unnamed database no longer gets PostgreSQL:\n%s", commandText(unnamed))
	}
}

// MySQL's KILL is written down beside pg_terminate_backend and dropped the
// same way.
func TestMySQLKillIsNeverEmitted(t *testing.T) {
	raw := dbPoolCommands(poolSignals("mysql"), Target{})
	var listed bool
	for _, c := range raw {
		listed = listed || (c.Safety == SafetyDestructive && strings.HasPrefix(c.Command, "KILL"))
	}
	if !listed {
		t.Fatal("the MySQL pool commands no longer list KILL as destructive")
	}
	book, _ := matched(Match(poolSignals("mysql"), Target{}), DBPoolExhaustion)
	if strings.Contains(commandText(book), "KILL") {
		t.Fatal("KILL was emitted")
	}
}

// Throttling is its own finding, not CPU saturation: a container at 40% of
// the host can spend a third of its scheduling periods stalled against its
// quota, and the fix is the quota or the runtime's idea of its cores, not a
// profile of the hot function.
func TestThrottlingMatchesWithoutSaturation(t *testing.T) {
	books := Match(Signals{Service: "order", CPU: 0.4, CPUThrottled: 0.3, LatencyRatio: 2},
		Target{Platform: PlatformDocker, Project: "shop"})
	book, ok := matched(books, CPUThrottling)
	if !ok {
		t.Fatalf("throttling did not match: %#v", books)
	}
	if _, ok := matched(books, CPUSaturation); ok {
		t.Fatal("a container at 40% CPU was offered the saturation playbook")
	}
	var sawStat bool
	for _, c := range book.Commands {
		if strings.Contains(c.Command, "cpu.stat") && strings.Contains(c.Command, "-p shop") && strings.Contains(c.Command, "order") {
			sawStat = true
		}
	}
	if !sawStat {
		t.Fatalf("no command reads the container's own throttling counters: %#v", book.Commands)
	}

	if _, ok := matched(Match(Signals{Service: "order", CPUThrottled: 0.05, LatencyRatio: 2}, Target{Platform: PlatformDocker}), CPUThrottling); ok {
		t.Fatal("5% of periods throttled matched the throttling playbook")
	}
}
