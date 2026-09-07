package code

import "testing"

func factsFor(t *testing.T, file, src string) FileFacts {
	t.Helper()
	facts, err := Parse(file, []byte(src))
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	return facts
}

func findCall(facts FileFacts, callee string) (CallSite, bool) {
	for _, call := range facts.Calls {
		if call.Callee == callee {
			return call, true
		}
	}
	return CallSite{}, false
}

func findSymbol(facts FileFacts, qualified string) (Symbol, bool) {
	for _, symbol := range facts.Symbols {
		if symbol.Qualified() == qualified {
			return symbol, true
		}
	}
	return Symbol{}, false
}

const goSource = `package pay

import (
	"context"
	"net/http"
	"time"
)

// Client calls the payment provider.
type Client struct{ http *http.Client }

func (c *Client) Charge(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := c.http.Do(request(ctx))
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (c *Client) ChargeAll(ids []string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, id := range ids {
		rows, err := db.Query("SELECT 1")
		if err != nil {
		}
		_ = rows
		_ = c.http.Get(id)
	}
	return tx.Commit()
}

func register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/orders", createOrder)
}
`

func TestGoParserSymbolsAndContext(t *testing.T) {
	facts := factsFor(t, "internal/pay/client.go", goSource)

	if facts.Package != "pay" {
		t.Fatalf("package = %q", facts.Package)
	}
	charge, ok := findSymbol(facts, "Client.Charge")
	if !ok {
		t.Fatalf("Client.Charge not found in %+v", facts.Symbols)
	}
	if charge.Kind != SymbolMethod || !charge.Exported {
		t.Fatalf("Charge = %+v", charge)
	}
	if !charge.Contains(charge.StartLine+2) || charge.EndLine <= charge.StartLine {
		t.Fatalf("Charge bounds are wrong: %+v", charge)
	}

	// The deadline is on the context, so the outbound call counts as bounded.
	do, ok := findCall(facts, "c.http.Do")
	if !ok {
		t.Fatal("c.http.Do not recorded")
	}
	if !do.HasTimeout {
		t.Fatal("a call under context.WithTimeout was reported as unbounded")
	}
	if do.Symbol != "Client.Charge" {
		t.Fatalf("call attributed to %q", do.Symbol)
	}

	// A query inside a loop inside a transaction: all three facts at once.
	query, ok := findCall(facts, "db.Query")
	if !ok {
		t.Fatal("db.Query not recorded")
	}
	if query.LoopDepth != 1 {
		t.Fatalf("loop depth = %d", query.LoopDepth)
	}
	if !query.InTransaction {
		t.Fatal("query inside db.Begin was not marked transactional")
	}
	if query.Kind != CallDatabase {
		t.Fatalf("query kind = %s", query.Kind)
	}
	if get, ok := findCall(facts, "c.http.Get"); !ok || get.HasTimeout {
		t.Fatalf("unbounded http call in a loop: %+v", get)
	}

	// `if err != nil {}` with an empty body is Go's swallowed exception.
	swallowed := false
	for _, handler := range facts.Handlers {
		if handler.Body == 0 && !handler.Rethrows && !handler.Logs {
			swallowed = true
		}
	}
	if !swallowed {
		t.Fatalf("empty error check not recorded: %+v", facts.Handlers)
	}

	if len(facts.Routes) != 1 {
		t.Fatalf("routes = %+v", facts.Routes)
	}
	if facts.Routes[0].Method != "POST" || facts.Routes[0].Path != "/api/orders" {
		t.Fatalf("route = %+v", facts.Routes[0])
	}
	if facts.Routes[0].Handler != "createOrder" {
		t.Fatalf("handler = %q", facts.Routes[0].Handler)
	}
}

func TestSymbolAtResolvesTheInnermostSymbol(t *testing.T) {
	facts := factsFor(t, "internal/pay/client.go", goSource)
	charge, _ := findSymbol(facts, "Client.Charge")
	symbol, ok := facts.SymbolAt(charge.StartLine + 3)
	if !ok || symbol.Qualified() != "Client.Charge" {
		t.Fatalf("SymbolAt = %+v (%v)", symbol, ok)
	}
}

const tsSource = "@Controller('orders')\n" + `export class OrderController {
  constructor(private readonly service: OrderService) {}

  @Post(':id/pay')
  async pay(id: string): Promise<void> {
    try {
      for (const item of items) {
        await this.repo.findOne(item);
      }
      await axios.post('https://payments/charge', body);
    } catch (Exception) {
    }
  }
}
`

func TestScannerTypeScript(t *testing.T) {
	facts := factsFor(t, "src/order.controller.ts", tsSource)

	if _, ok := findSymbol(facts, "OrderController"); !ok {
		t.Fatalf("class not found: %+v", facts.Symbols)
	}
	pay, ok := findSymbol(facts, "OrderController.pay")
	if !ok {
		t.Fatalf("method not found: %+v", facts.Symbols)
	}
	if pay.Kind != SymbolMethod || !pay.Async {
		t.Fatalf("pay = %+v", pay)
	}

	if len(facts.Routes) != 1 {
		t.Fatalf("routes = %+v", facts.Routes)
	}
	route := facts.Routes[0]
	if route.Method != "POST" || route.Path != "/orders/:id/pay" || route.Handler != "OrderController.pay" {
		t.Fatalf("route = %+v", route)
	}

	find, ok := findCall(facts, "this.repo.findOne")
	if !ok {
		t.Fatalf("repo call not recorded: %+v", facts.Calls)
	}
	// Inside the loop, inside a try — but not inside the catch: the calls a
	// handler block makes are a different question from the calls it guards.
	if find.LoopDepth != 1 || find.InCatch {
		t.Fatalf("context wrong: %+v", find)
	}
	post, ok := findCall(facts, "axios.post")
	if !ok || post.Kind != CallHTTP || post.HasTimeout {
		t.Fatalf("axios call = %+v", post)
	}

	if len(facts.Handlers) != 1 || !facts.Handlers[0].Broad || facts.Handlers[0].Logs {
		t.Fatalf("handlers = %+v", facts.Handlers)
	}
}

const pythonSource = `from flask import Flask

app = Flask(__name__)

@app.route("/orders", methods=["POST"])
def create_order(payload):
    for item in payload:
        db.execute("INSERT INTO items VALUES (1)")
    try:
        requests.post("https://payments/charge")
    except Exception:
        pass
`

func TestScannerPython(t *testing.T) {
	facts := factsFor(t, "app/orders.py", pythonSource)

	create, ok := findSymbol(facts, "create_order")
	if !ok {
		t.Fatalf("function not found: %+v", facts.Symbols)
	}
	if create.EndLine <= create.StartLine {
		t.Fatalf("indentation block not closed: %+v", create)
	}
	if len(facts.Routes) != 1 || facts.Routes[0].Method != "POST" || facts.Routes[0].Path != "/orders" {
		t.Fatalf("routes = %+v", facts.Routes)
	}
	if facts.Routes[0].Handler != "create_order" {
		t.Fatalf("handler = %q", facts.Routes[0].Handler)
	}
	execute, ok := findCall(facts, "db.execute")
	if !ok || execute.LoopDepth != 1 || execute.Kind != CallDatabase {
		t.Fatalf("db call = %+v", execute)
	}
	post, ok := findCall(facts, "requests.post")
	if !ok || post.Kind != CallHTTP || post.InCatch {
		t.Fatalf("http call = %+v", post)
	}
	if len(facts.Handlers) != 1 || !facts.Handlers[0].Broad {
		t.Fatalf("handlers = %+v", facts.Handlers)
	}
}

const javaSource = `package com.acme.pay;

import org.springframework.web.bind.annotation.PostMapping;

@RestController
@RequestMapping("/api")
public class PaymentController {

    @PostMapping("/charge")
    public Response charge(Request request) {
        try {
            return client.execute(request);
        } catch (Exception e) {
            log.error("failed", e);
            return null;
        }
    }
}
`

func TestScannerJava(t *testing.T) {
	facts := factsFor(t, "src/main/java/com/acme/pay/PaymentController.java", javaSource)

	if _, ok := findSymbol(facts, "PaymentController"); !ok {
		t.Fatalf("class not found: %+v", facts.Symbols)
	}
	if _, ok := findSymbol(facts, "PaymentController.charge"); !ok {
		t.Fatalf("method not found: %+v", facts.Symbols)
	}
	if len(facts.Routes) != 1 {
		t.Fatalf("routes = %+v", facts.Routes)
	}
	if facts.Routes[0].Path != "/api/charge" || facts.Routes[0].Method != "POST" {
		t.Fatalf("route = %+v", facts.Routes[0])
	}
	execute, ok := findCall(facts, "client.execute")
	if !ok || execute.HasTimeout {
		t.Fatalf("execute call = %+v", execute)
	}
	if len(facts.Handlers) != 1 || !facts.Handlers[0].Broad || !facts.Handlers[0].Logs {
		t.Fatalf("handlers = %+v", facts.Handlers)
	}
	if len(facts.Imports) != 1 {
		t.Fatalf("imports = %+v", facts.Imports)
	}
}

func TestDetectLanguageAndIndexable(t *testing.T) {
	cases := map[string]Language{
		"a.go": LangGo, "a.ts": LangTypeScript, "a.tsx": LangTypeScript,
		"a.js": LangJavaScript, "A.java": LangJava, "a.py": LangPython, "a.md": LangUnknown,
	}
	for file, want := range cases {
		if got := DetectLanguage(file); got != want {
			t.Fatalf("DetectLanguage(%q) = %q, want %q", file, got, want)
		}
	}
	for _, skip := range []string{"node_modules/x/a.js", "vendor/a.go", "a.pb.go", "docs/a.md", "web/dist/a.js"} {
		if Indexable(skip) {
			t.Fatalf("%q should not be indexed", skip)
		}
	}
	if !Indexable("internal/code/parse.go") {
		t.Fatal("a normal source file should be indexed")
	}
}

func TestRelationsFromFacts(t *testing.T) {
	facts := factsFor(t, "internal/pay/client.go", goSource)
	relations := facts.Relations()

	calls, imports, contains := 0, 0, 0
	for _, relation := range relations {
		switch relation.Type {
		case RelationCalls:
			calls++
		case RelationImports:
			imports++
		case RelationContains:
			contains++
		}
	}
	if calls == 0 || imports != 3 || contains == 0 {
		t.Fatalf("relations = calls %d imports %d contains %d", calls, imports, contains)
	}
}
