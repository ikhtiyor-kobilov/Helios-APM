package causal

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// The property the whole feature rests on: the same problem with different
// data in the message is one issue.
func TestFingerprintCollapsesDynamicValues(t *testing.T) {
	a := FingerprintInput{
		Service: "order", Exception: "TimeoutError",
		Message: "connection timeout orderId=123", Endpoint: "/checkout",
	}
	b := a
	b.Message = "connection timeout orderId=999"

	if Fingerprint(a) != Fingerprint(b) {
		t.Fatalf("two order ids produced two issues: %q vs %q", Fingerprint(a), Fingerprint(b))
	}
}

func TestFingerprintSeparatesDifferentProblems(t *testing.T) {
	base := FingerprintInput{
		Service: "order", Exception: "TimeoutError",
		Message: "connection timeout", Endpoint: "/checkout",
	}

	cases := map[string]func(*FingerprintInput){
		"another service":   func(in *FingerprintInput) { in.Service = "payment" },
		"another exception": func(in *FingerprintInput) { in.Exception = "ConnectionRefused" },
		"another endpoint":  func(in *FingerprintInput) { in.Endpoint = "/refund" },
		"another message":   func(in *FingerprintInput) { in.Message = "pool exhausted" },
		"a dependency":      func(in *FingerprintInput) { in.Dependency = "postgres" },
		"a status class":    func(in *FingerprintInput) { in.HTTPStatus = 503 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			other := base
			mutate(&other)
			if Fingerprint(base) == Fingerprint(other) {
				t.Fatalf("%s collapsed onto the same fingerprint", name)
			}
		})
	}
}

// The status *class* rather than the code: an upstream cycling through 500,
// 502 and 503 during one outage is one problem, not three.
func TestFingerprintUsesTheStatusClass(t *testing.T) {
	a := FingerprintInput{Service: "gateway", Message: "upstream failed", HTTPStatus: 500}
	b := a
	b.HTTPStatus = 503
	if Fingerprint(a) != Fingerprint(b) {
		t.Fatal("500 and 503 produced two issues")
	}

	c := a
	c.HTTPStatus = 404
	if Fingerprint(a) == Fingerprint(c) {
		t.Fatal("a 4xx and a 5xx are not the same problem")
	}
}

func TestFingerprintIsStableAndShort(t *testing.T) {
	in := FingerprintInput{Service: "order", Message: "boom"}
	first := Fingerprint(in)
	if first != Fingerprint(in) {
		t.Fatal("Fingerprint is not deterministic")
	}
	if len(first) != fingerprintBytes*2 {
		t.Fatalf("fingerprint %q is %d characters, want %d", first, len(first), fingerprintBytes*2)
	}
}

// Nothing to identify must produce no identity: one fingerprint shared by every
// unattributable error would be worse than having none.
func TestFingerprintOfNothing(t *testing.T) {
	if got := Fingerprint(FingerprintInput{}); got != "" {
		t.Fatalf("Fingerprint of an empty input = %q, want empty", got)
	}
}

func TestStackSignatureIgnoresLineNumbersAndAddresses(t *testing.T) {
	goStack := `github.com/acme/order/store.(*Pool).Acquire(0xc000112233, 0x14)
	/build/src/github.com/acme/order/store/pool.go:118 +0x1f
github.com/acme/order/api.checkout(0xc0004410a0)
	/build/src/github.com/acme/order/api/handler.go:64 +0x2a5`

	// The same build after a comment was added: every line number moved.
	shifted := strings.ReplaceAll(goStack, "pool.go:118", "pool.go:121")
	shifted = strings.ReplaceAll(shifted, "handler.go:64", "handler.go:70")
	// A different pod unpacked the source somewhere else.
	shifted = strings.ReplaceAll(shifted, "/build/src/", "/srv/app/")
	// Different pointer values, as every call has.
	shifted = strings.ReplaceAll(shifted, "0xc000112233", "0xc000998877")

	if StackSignature(goStack) != StackSignature(shifted) {
		t.Fatalf("the same stack produced two signatures:\n%s\n%s",
			StackSignature(goStack), StackSignature(shifted))
	}
	if strings.Contains(StackSignature(goStack), "118") {
		t.Fatalf("a line number survived: %q", StackSignature(goStack))
	}
}

func TestStackSignatureAcrossRuntimes(t *testing.T) {
	java := `java.net.SocketTimeoutException: Read timed out
	at java.base/java.net.SocketInputStream.read(SocketInputStream.java:168)
	at com.acme.PaymentClient.charge(PaymentClient.java:88)`
	python := `Traceback (most recent call last):
  File "/app/order/views.py", line 42, in checkout
    return pay(order)
  File "/app/order/pay.py", line 17, in pay
    raise TimeoutError()`

	for name, stack := range map[string]string{"java": java, "python": python} {
		t.Run(name, func(t *testing.T) {
			sig := StackSignature(stack)
			if sig == "" {
				t.Fatal("no signature")
			}
			for _, digits := range []string{"168", "88", "42", "17"} {
				if strings.Contains(sig, digits) {
					t.Fatalf("a line number survived in %q", sig)
				}
			}
		})
	}
}

func TestStackSignatureIsBounded(t *testing.T) {
	var deep strings.Builder
	for i := 0; i < 50; i++ {
		deep.WriteString("at com.acme.Frame")
		deep.WriteString("X(Frame.java:1)\n")
	}
	if frames := strings.Count(StackSignature(deep.String()), "|") + 1; frames > maxStackFrames {
		t.Fatalf("kept %d frames, want at most %d", frames, maxStackFrames)
	}
}

func TestLocationPrefersWhatTheRuntimeReported(t *testing.T) {
	in := FingerprintInput{File: "/build/src/store/pool.go", Function: "Acquire"}
	if got := in.Location(); got != "pool.go:Acquire" {
		t.Fatalf("Location() = %q", got)
	}

	in = FingerprintInput{Class: "com.acme.PaymentClient", Function: "charge"}
	if got := in.Location(); got != "com.acme.PaymentClient.charge" {
		t.Fatalf("Location() = %q", got)
	}

	// Neither: the top frame of the stack.
	in = FingerprintInput{Stack: "at com.acme.PaymentClient.charge(PaymentClient.java:88)\nat x.y(z:1)"}
	if got := in.Location(); !strings.Contains(got, "PaymentClient") {
		t.Fatalf("Location() = %q, want the top frame", got)
	}

	// Nothing at all: the endpoint is the only position an uninstrumented
	// failure has.
	in = FingerprintInput{Endpoint: "/checkout"}
	if got := in.Location(); got != "/checkout" {
		t.Fatalf("Location() = %q", got)
	}
}

func TestFromSpanUsesTheRouteTemplate(t *testing.T) {
	span := &model.Span{
		ServiceName: "gateway", HTTPRoute: "/orders/{id}", HTTPStatusCode: 500,
		StatusMessage: "upstream timeout",
		Attributes:    map[string]string{attrExceptionType: "TimeoutError"},
	}
	in := FromSpan(span)
	if in.Endpoint != "/orders/{id}" {
		t.Fatalf("Endpoint = %q, want the route template", in.Endpoint)
	}
	if in.Exception != "TimeoutError" {
		t.Fatalf("Exception = %q", in.Exception)
	}
	// The exception message wins over the framework's status message.
	span.Attributes[attrExceptionMessage] = "read timed out"
	if got := FromSpan(span).Message; got != "read timed out" {
		t.Fatalf("Message = %q, want the exception's own", got)
	}
}

// A service span is not its own dependency; a client span's peer is.
func TestFromSpanDependency(t *testing.T) {
	server := &model.Span{ServiceName: "order", Kind: model.KindServer, PeerService: "gateway"}
	if got := FromSpan(server).Dependency; got != "" {
		t.Fatalf("Dependency = %q on a server span, want empty", got)
	}

	client := &model.Span{
		ServiceName: "order", Kind: model.KindClient,
		DBSystem: "postgresql", DBName: "orders",
	}
	if got := FromSpan(client).Dependency; got != "orders" {
		t.Fatalf("Dependency = %q, want the database name", got)
	}
}

func TestFromLogPrefersTheStoredTemplate(t *testing.T) {
	record := &model.LogRecord{
		ServiceName: "order", Body: "timeout for order 12345",
		PatternTemplate: "timeout for order <num>",
	}
	if got := FromLog(record).Message; got != "timeout for order <num>" {
		t.Fatalf("Message = %q, want the stored template", got)
	}

	// No template stored: the body, which NormalizeMessage will template
	// anyway, so the two paths agree.
	record.PatternTemplate = ""
	a := Fingerprint(FromLog(record))
	record.PatternTemplate = "timeout for order <num>"
	if b := Fingerprint(FromLog(record)); a != b {
		t.Fatalf("templating at read time and at ingest disagreed: %q vs %q", a, b)
	}
}

func TestDescribe(t *testing.T) {
	got := Describe(model.Issue{
		Service: "payment", Exception: "TimeoutError",
		Location: "PaymentClient.charge", OccurrenceCount: 412,
	})
	want := "TimeoutError in payment at PaymentClient.charge, 412 times"
	if got != want {
		t.Fatalf("Describe() = %q, want %q", got, want)
	}
}
