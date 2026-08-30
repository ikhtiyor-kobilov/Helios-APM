package otlp

import (
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
)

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
