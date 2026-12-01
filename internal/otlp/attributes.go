package otlp

import (
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/helios-io/helios/internal/causal"
)

// storedValue is attributeValue as it is allowed to be stored.
//
// A credential sent as an attribute — an Authorization header an
// instrumentation recorded, a `db.password` in the resource — is replaced
// here, before the WAL, ClickHouse, a trace page or a Telegram message ever
// holds it: redaction after storage is redaction somebody can forget. The key
// test is the same one the investigation's evidence uses (causal.SensitiveKey).
// A typed number or boolean is kept whatever its key: a token count is not a
// token, and no secret is sent as an int.
func storedValue(key string, v *commonv1.AnyValue) string {
	value := attributeValue(v)
	if value == "" || !textValue(v) {
		return value
	}
	if sensitive(key) {
		return causal.Redact(key, value)
	}
	// An exception's message and stack are free text the application wrote,
	// and a failed connection writes its connection string into them:
	// `connect postgres://app:hunter2@db:5432` is in both. Only failing spans
	// carry them, so the full text redaction costs nothing on the hot path.
	if freeText(key) {
		return causal.RedactText(value)
	}
	return value
}

// freeText says an attribute is an error's own words, redacted as text.
func freeText(key string) bool {
	return key == "exception.message" || key == "exception.stacktrace"
}

// sensitiveKeys remembers SensitiveKey's answer per attribute key. The same
// few hundred keys arrive on every span, and folding each one again cost a
// third of decode time. Bounded, because the keys are caller input: past the
// cap a key is simply checked every time.
var sensitiveKeys = struct {
	sync.RWMutex
	known map[string]bool
}{known: make(map[string]bool, 512)}

const sensitiveKeysCap = 8192

func sensitive(key string) bool {
	sensitiveKeys.RLock()
	answer, ok := sensitiveKeys.known[key]
	sensitiveKeys.RUnlock()
	if ok {
		return answer
	}
	answer = causal.SensitiveKey(key)
	sensitiveKeys.Lock()
	if len(sensitiveKeys.known) < sensitiveKeysCap {
		sensitiveKeys.known[key] = answer
	}
	sensitiveKeys.Unlock()
	return answer
}

func textValue(v *commonv1.AnyValue) bool {
	switch v.GetValue().(type) {
	case *commonv1.AnyValue_IntValue, *commonv1.AnyValue_DoubleValue, *commonv1.AnyValue_BoolValue:
		return false
	}
	return true
}

// redactText removes credentials written inside a free-text value — a
// connection string in a statement, a token in a query string. The patterns
// are regular expressions, so a value with no '=' or ':' (where every one of
// them needs a separator or a scheme) skips them: the hot path is a statement
// per span.
func redactText(value string) string {
	if !strings.ContainsAny(value, "=:") && !strings.Contains(value, "eyJ") && !strings.Contains(value, "-----BEGIN") {
		return value
	}
	return causal.RedactText(value)
}

// attributeValue renders an OTLP attribute as a string.
//
// ClickHouse stores attributes as Map(String, String): one column type for
// every attribute, no schema migration when a service adds a field, and a
// bloom filter that works across all of them. The cost is that numbers are
// compared as text, which is why the semantic conventions that matter are
// promoted to typed columns instead.
func attributeValue(v *commonv1.AnyValue) string {
	if v == nil {
		return ""
	}

	switch value := v.Value.(type) {
	case *commonv1.AnyValue_StringValue:
		return value.StringValue
	case *commonv1.AnyValue_IntValue:
		return strconv.FormatInt(value.IntValue, 10)
	case *commonv1.AnyValue_DoubleValue:
		return strconv.FormatFloat(value.DoubleValue, 'g', -1, 64)
	case *commonv1.AnyValue_BoolValue:
		return strconv.FormatBool(value.BoolValue)
	case *commonv1.AnyValue_BytesValue:
		return hex.EncodeToString(value.BytesValue)
	case *commonv1.AnyValue_ArrayValue:
		return renderArray(value.ArrayValue)
	case *commonv1.AnyValue_KvlistValue:
		return renderKVList(value.KvlistValue)
	default:
		return ""
	}
}

// attributeInt reads a numeric attribute. Some SDKs send status codes as
// strings, so the string form is parsed too.
func attributeInt(v *commonv1.AnyValue) int64 {
	if v == nil {
		return 0
	}
	switch value := v.Value.(type) {
	case *commonv1.AnyValue_IntValue:
		return value.IntValue
	case *commonv1.AnyValue_DoubleValue:
		return int64(value.DoubleValue)
	case *commonv1.AnyValue_StringValue:
		n, err := strconv.ParseInt(value.StringValue, 10, 64)
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

func renderArray(a *commonv1.ArrayValue) string {
	if a == nil || len(a.Values) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, v := range a.Values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(attributeValue(v)))
	}
	b.WriteByte(']')
	return b.String()
}

func renderKVList(l *commonv1.KeyValueList) string {
	if l == nil || len(l.Values) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, kv := range l.Values {
		if kv == nil {
			continue
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(kv.Key))
		b.WriteByte(':')
		b.WriteString(strconv.Quote(attributeValue(kv.Value)))
	}
	b.WriteByte('}')
	return b.String()
}

// unixNano converts an OTLP timestamp. Zero means "not set" in OTLP, and
// time.Unix(0, 0) would place such a span in 1970 where it would break every
// partition-pruned query it touches.
func unixNano(ns uint64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(ns)).UTC()
}
