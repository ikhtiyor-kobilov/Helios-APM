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

// Production: edgeproof-bot's httpx.ConnectTimeout carried the status
// "ConnectTimeout: " and the incident list read "httpx.ConnectTimeout:
// ConnectTimeout:".
func TestTypeOnlyMessage(t *testing.T) {
	cases := []struct {
		exception, message string
		want               bool
	}{
		{"httpx.ConnectTimeout", "ConnectTimeout: ", true},
		{"httpx.ConnectTimeout", "httpx.ConnectTimeout", true},
		{"Outer$Inner", "Inner:", true},
		{"httpx.ReadTimeout", "The read operation timed out", false},
		{"httpx.ConnectError", "", false},
		{"", "ConnectError:", false},
		{"ValueError", "ValueError: bad sku", false},
	}
	for _, c := range cases {
		if got := TypeOnlyMessage(c.exception, c.message); got != c.want {
			t.Errorf("TypeOnlyMessage(%q, %q) = %v, want %v", c.exception, c.message, got, c.want)
		}
	}
}

// With no exception an issue is named by its real message, never by the
// shape that groups it.
func TestDescribeNamesAnIssueByItsRealMessage(t *testing.T) {
	issue := model.Issue{
		Service: "web", Message: "upstream ? answered ?", SampleMessage: "upstream api:4000 answered 502",
		Endpoint: "/api/health", OccurrenceCount: 3,
	}
	if got, want := Describe(issue), "upstream api:4000 answered 502 in web at /api/health, 3 times"; got != want {
		t.Fatalf("Describe() = %q, want %q", got, want)
	}
	if got := DescribePhrase(issue).Args["error"]; got != "upstream api:4000 answered 502" {
		t.Fatalf("DescribePhrase error = %v", got)
	}
}

// The JavaScript SDK records a DOMException's legacy numeric code as its
// type. The name is in the stack; anything short of that evidence is kept.
func TestExceptionTypeNamesANumericCodeFromItsStack(t *testing.T) {
	const timeout = "The operation was aborted due to timeout"
	stack := "TimeoutError: " + timeout + "\n    at new DOMException (node:internal/per_context/domexception:76:18)"
	cases := []struct {
		name, typ, message, stack, want string
	}{
		{"numeric code, stack names it", "23", timeout, stack, "TimeoutError"},
		{"a string code is already a name", "UND_ERR_SOCKET", "other side closed", "SocketError: other side closed", "UND_ERR_SOCKET"},
		{"no stack", "23", timeout, "", "23"},
		{"the stack is about another message", "23", "something else", stack, "23"},
		{"first line is not Name: message", "23", timeout, "    at foo (bar.js:1:1)", "23"},
		{"empty type stays empty", "", timeout, stack, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ExceptionType(c.typ, c.message, c.stack); got != c.want {
				t.Errorf("ExceptionType(%q) = %q, want %q", c.typ, got, c.want)
			}
		})
	}
}
