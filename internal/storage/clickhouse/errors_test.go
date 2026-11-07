package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildErrorsQuery_KeepsASpanThatFailedWithoutAnException(t *testing.T) {
	sql, args := buildErrorsQuery("helios", model.ErrorFilter{Range: window})
	assertBindable(t, sql, args)

	// A returned error or a 500 with nothing thrown is still a failure. An
	// ARRAY JOIN over an empty event array drops it, and the list would then
	// be missing exactly the failures that are hardest to find.
	if strings.Contains(sql, "ARRAY JOIN") {
		t.Errorf("a span that failed without an exception event is dropped:\n%s", sql)
	}
	if !strings.Contains(sql, "status_message") {
		t.Errorf("a failure with no exception has nothing to be grouped by:\n%s", sql)
	}
	if !strings.Contains(sql, "status_code = 'error'") {
		t.Errorf("the read is not restricted to failures:\n%s", sql)
	}
}

func TestBuildErrorsQuery_CollapsesTheMessageToItsShape(t *testing.T) {
	sql, _ := buildErrorsQuery("helios", model.ErrorFilter{Range: window})

	// `order 8412 not found` and `order 8413 not found` are one failure that
	// happened twice. Grouping by the text is a list of unique strings.
	if !strings.Contains(sql, "replaceRegexpAll") {
		t.Errorf("messages keep their literals:\n%s", sql)
	}
}

func TestBuildErrorsQuery_TakesTheFirstExceptionAndTheLatestTrace(t *testing.T) {
	sql, _ := buildErrorsQuery("helios", model.ErrorFilter{Range: window})

	// A retry loop records several exceptions. The first is what happened; the
	// rest are what was done about it.
	if !strings.Contains(sql, "arrayFirstIndex") {
		t.Errorf("the exception is not taken from the first event:\n%s", sql)
	}
	// The most recent trace, because a row is meant to be one click from the
	// thing itself — and an old trace may already be past retention.
	if !strings.Contains(sql, "argMax(trace_id, timestamp)") {
		t.Errorf("the sample trace is not the most recent one:\n%s", sql)
	}
}

func TestBuildErrorsQuery_ScopesAndBounds(t *testing.T) {
	sql, args := buildErrorsQuery("helios", model.ErrorFilter{
		Range: window, Service: "checkout", Environment: "production",
		Limit: 10_000, AllowedServices: []string{"checkout"},
	})
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "LIMIT 100") {
		t.Errorf("an absurd limit is not clamped:\n%s", sql)
	}
	if !strings.Contains(sql, "service_name IN (?)") {
		t.Errorf("the scope did not reach the query:\n%s", sql)
	}
}

func TestBuildErrorsQuery_CarriesTheStackAndTheCodeAttributes(t *testing.T) {
	sql, _ := buildErrorsQuery("helios", model.ErrorFilter{Range: window})

	// The stack is the exception event's own: OTel SDKs record it there, not
	// on the span. The span attribute is the fallback for hand-rolled spans.
	if !strings.Contains(sql, "['exception.stacktrace']") {
		t.Errorf("the stack trace is not read:\n%s", sql)
	}
	// Both the current semantic-convention names and the deprecated ones,
	// because agents in the field send either.
	for _, key := range []string{"code.file.path", "code.filepath", "code.function.name", "code.function", "code.line.number", "code.lineno"} {
		if !strings.Contains(sql, "'"+key+"'") {
			t.Errorf("code attribute %s is not read:\n%s", key, sql)
		}
	}
}

func TestErrorLocation(t *testing.T) {
	java := "java.lang.IllegalStateException: no stock\n" +
		"\tat java.base/java.util.Objects.requireNonNull(Objects.java:233)\n" +
		"\tat uz.shop.orders.OrderService.place(OrderService.java:142)\n" +
		"\tat org.springframework.web.servlet.FrameworkServlet.service(FrameworkServlet.java:897)\n"
	python := "Traceback (most recent call last):\n" +
		"  File \"/app/orders.py\", line 12, in place\n" +
		"    stock.take(item)\n" +
		"  File \"/app/stock.py\", line 40, in take\n" +
		"    raise OutOfStock()\n"

	cases := []struct {
		name, stack, file, function, line, want string
	}{
		{"java skips the runtime to the app frame", java, "", "", "", "OrderService.java:142 · uz.shop.orders.OrderService.place"},
		{"python innermost is printed last", python, "", "", "", "stock.py:40 · take"},
		{"the stack wins over the span's own code attributes", java, "/src/Other.java", "other", "9", "OrderService.java:142 · uz.shop.orders.OrderService.place"},
		{"code attributes when there is no stack", "", "/app/src/orders.go", "main.place", "77", "orders.go:77 · main.place"},
		{"a file alone", "", "/app/src/orders.go", "", "", "orders.go"},
		{"a function alone", "", "", "main.place", "", "main.place"},
		{"nothing to say", "", "", "", "", ""},
	}
	for _, c := range cases {
		if got := errorPlaceOf(c.stack, c.file, c.function, c.line).location; got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
