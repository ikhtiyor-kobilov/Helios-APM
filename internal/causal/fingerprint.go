package causal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/helios-io/helios/internal/logs"
	"github.com/helios-io/helios/internal/model"
)

// Error fingerprinting: one identity for one problem.
//
// A production incident emits a hundred thousand error rows and contains three
// problems. Grouping them is not a nicety — it is the difference between a
// list an operator can read and a stream they cannot. The identity has to be
// stable across processes and across restarts, so it is a digest of normalised
// parts and nothing else: no counters, no clock, no coordination.
//
// The normalisation of the message half reuses logs.Pattern, which is what the
// log pillar already groups by. Two subsystems deciding independently that
// `orderId=123` and `orderId=999` are the same shape would eventually disagree.

const (
	// fingerprintBytes is how much of the digest is kept. Eight bytes is 2^64
	// identities: a collision needs about five billion distinct issues before
	// it is likely, and a shorter id is one an operator can actually quote.
	fingerprintBytes = 8

	// maxStackFrames is how deep the structure goes. The top few frames are
	// the error's identity; below them is the request machinery every error in
	// the process shares, and including it makes two unrelated failures look
	// alike.
	maxStackFrames = 8

	// maxMessageRunes bounds the normalised message. A serialised payload in
	// an error string is not part of its identity.
	maxMessageRunes = 200
)

// FingerprintInput is everything that can contribute to an issue's identity.
//
// Every field is optional. A log line has no exception type, a failing span
// often has no stack, and an infrastructure error has neither; the digest is
// over whatever was actually present, which is why a service that starts
// reporting stacks does not silently re-fingerprint its whole history — the
// stack is only one of several parts and the rest stay put.
type FingerprintInput struct {
	Service string
	// Exception is the type name: `java.net.SocketTimeoutException`,
	// `psycopg2.OperationalError`, `*net.OpError`.
	Exception string
	// Message is the raw text. It is normalised here rather than by the
	// caller, so every call site groups the same way.
	Message string
	// Endpoint must be the route template. A filled-in path makes every
	// request its own issue, which is the failure mode this function exists to
	// prevent.
	Endpoint   string
	Dependency string
	HTTPStatus uint16
	// Stack is the raw stack trace in whatever format the runtime writes. Only
	// its structure is used.
	Stack string
	// File, Function and Class are used when the runtime reported them
	// separately instead of as a trace.
	File     string
	Function string
	Class    string
}

var (
	// Line and column suffixes: `Bar.java:12`, `file.go:120`, `app.js:3:17`.
	frameLineNumbers = regexp.MustCompile(`:\d+(?::\d+)?\b`)
	// Go's `+0x1f` offsets and any bare address.
	frameOffsets = regexp.MustCompile(`\s*\+?0[xX][0-9a-fA-F]+`)
	// Go's argument lists, which carry pointer values that differ per call.
	frameArgs = regexp.MustCompile(`\((?:0[xX][0-9a-fA-F]+|[^)]*0[xX][0-9a-fA-F]+[^)]*)\)`)
	// A path with directories in it, so two deployments that unpacked into
	// different roots produce one fingerprint.
	framePaths = regexp.MustCompile(`(?:[A-Za-z]:)?(?:/[^\s:,)"']+)+`)
	// Python's `, line 12,` — a line number that is not a colon suffix.
	pyLineNumbers = regexp.MustCompile(`,\s*line\s+\d+`)
)

// NormalizeMessage collapses the variable parts of an error message.
//
// It is logs.Pattern plus a length bound: the log pillar already groups by
// that template, and an issue whose message shape disagrees with the log
// pattern it came from would be an issue nobody could join back to its lines.
func NormalizeMessage(message string) string {
	template := logs.Pattern(strings.TrimSpace(message))
	runes := []rune(template)
	if len(runes) > maxMessageRunes {
		return string(runes[:maxMessageRunes]) + "…"
	}
	return template
}

// StackSignature reduces a stack trace to its shape.
//
// Line numbers, addresses, argument values and directory prefixes are removed,
// because all four change between two occurrences of the same bug — a
// redeployment shifts every line number by the size of an added comment.
// What is left is the ordered frame names, which is the part that identifies
// the code path.
func StackSignature(stack string) string {
	if strings.TrimSpace(stack) == "" {
		return ""
	}

	frames := make([]string, 0, maxStackFrames)
	for _, raw := range strings.Split(stack, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}

		line = pyLineNumbers.ReplaceAllString(line, "")
		line = frameArgs.ReplaceAllString(line, "()")
		line = frameOffsets.ReplaceAllString(line, "")
		line = framePaths.ReplaceAllStringFunc(line, func(p string) string { return path.Base(p) })
		line = frameLineNumbers.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		frames = append(frames, line)
		if len(frames) == maxStackFrames {
			break
		}
	}
	return strings.Join(frames, "|")
}

// Location is where in the code the error happened, as one readable string.
//
// It prefers what the runtime reported explicitly, and falls back to the top
// frame of the stack. An issue with neither is located by its endpoint, which
// is the only position information an uninstrumented failure has.
func (in FingerprintInput) Location() string {
	switch {
	case in.File != "" && in.Function != "":
		return path.Base(in.File) + ":" + in.Function
	case in.Class != "" && in.Function != "":
		return in.Class + "." + in.Function
	case in.Function != "":
		return in.Function
	case in.File != "":
		return path.Base(in.File)
	}
	if sig := StackSignature(in.Stack); sig != "" {
		if idx := strings.IndexByte(sig, '|'); idx > 0 {
			return sig[:idx]
		}
		return sig
	}
	return in.Endpoint
}

// statusClass reduces an HTTP status to its class.
//
// 500 and 503 are the same problem shape often enough, and different often
// enough, that the class is the honest granularity: keeping the exact code
// would split one dependency outage across three fingerprints as the upstream
// cycled through them.
func statusClass(code uint16) string {
	if code == 0 {
		return ""
	}
	return strconv.Itoa(int(code/100)) + "xx"
}

// Fingerprint is the identity of one issue.
//
// The parts are joined in a fixed order with a separator that cannot appear in
// any of them, so `service=a, message=b` and `service=ab, message=` cannot
// collide.
func Fingerprint(in FingerprintInput) string {
	parts := []string{
		in.Service,
		in.Exception,
		NormalizeMessage(in.Message),
		in.Endpoint,
		in.Dependency,
		statusClass(in.HTTPStatus),
		in.Class,
		in.Function,
		path.Base(strings.TrimSpace(in.File)),
		StackSignature(in.Stack),
	}
	// A digest over parts that are all empty would be a single fingerprint
	// every unattributable error in the instance shares, which is worse than
	// having none.
	if allEmpty(parts) {
		return ""
	}

	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:fingerprintBytes])
}

func allEmpty(parts []string) bool {
	for _, p := range parts {
		if strings.TrimSpace(p) != "" && p != "." {
			return false
		}
	}
	return true
}

// Exception attribute keys, in the OTLP semantic conventions and in the two
// spellings that predate them.
const (
	attrExceptionType    = "exception.type"
	attrExceptionMessage = "exception.message"
	attrExceptionStack   = "exception.stacktrace"
	attrCodeFilepath     = "code.filepath"
	attrCodeFunction     = "code.function"
	attrCodeNamespace    = "code.namespace"
)

// FromSpan builds the fingerprint input for a failing span.
//
// The message prefers the exception attribute over the status message: a
// status message is often the framework's own wording of the failure, and the
// exception is the failure.
func FromSpan(span *model.Span) FingerprintInput {
	in := FingerprintInput{
		Service:    span.ServiceName,
		Exception:  span.Attributes[attrExceptionType],
		Message:    firstNonEmpty(span.Attributes[attrExceptionMessage], span.StatusMessage),
		Endpoint:   spanEndpoint(span),
		Dependency: spanDependency(span),
		HTTPStatus: span.HTTPStatusCode,
		Stack:      span.Attributes[attrExceptionStack],
		File:       span.Attributes[attrCodeFilepath],
		Function:   span.Attributes[attrCodeFunction],
		Class:      span.Attributes[attrCodeNamespace],
	}
	return in
}

// FromLog builds the fingerprint input for a log record.
//
// The template rather than the body: it is computed at ingest and stored, so
// using it here means the issue and the log pattern are the same grouping seen
// from two sides.
func FromLog(record *model.LogRecord) FingerprintInput {
	message := record.PatternTemplate
	if message == "" {
		message = record.Body
	}
	return FingerprintInput{
		Service:   record.ServiceName,
		Exception: record.Attributes[attrExceptionType],
		Message:   message,
		Endpoint:  firstNonEmpty(record.Attributes["http.route"], record.Attributes["url.template"]),
		Stack:     record.Attributes[attrExceptionStack],
		File:      record.Attributes[attrCodeFilepath],
		Function:  record.Attributes[attrCodeFunction],
		Class:     record.Attributes[attrCodeNamespace],
	}
}

// spanEndpoint is the route template, never the filled-in path.
func spanEndpoint(span *model.Span) string {
	if span.HTTPRoute != "" {
		return span.HTTPRoute
	}
	if span.RPCService != "" && span.RPCMethod != "" {
		return span.RPCService + "/" + span.RPCMethod
	}
	return span.Name
}

// spanDependency is what the span called, for a client span, and empty for a
// server span: a service is not its own dependency.
func spanDependency(span *model.Span) string {
	if span.Kind != model.KindClient && span.Kind != model.KindProducer {
		return ""
	}
	return firstNonEmpty(span.PeerService, span.DBName, span.DBSystem,
		span.MessagingSystem, span.NetPeerName)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Describe renders the issue as one sentence, the form a timeline and an alert
// both need and neither should compose itself.
func Describe(issue model.Issue) string {
	subject := issue.Exception
	if subject == "" {
		subject = issue.Message
	}
	if subject == "" {
		subject = "an error"
	}
	where := issue.Location
	if where == "" {
		where = issue.Endpoint
	}
	if where == "" {
		return fmt.Sprintf("%s in %s, %d times", subject, issue.Service, issue.OccurrenceCount)
	}
	return fmt.Sprintf("%s in %s at %s, %d times", subject, issue.Service, where, issue.OccurrenceCount)
}
