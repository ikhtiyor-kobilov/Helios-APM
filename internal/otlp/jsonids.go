package otlp

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// idFields are the OTLP JSON keys whose values are hex-encoded identifiers.
// Both the lowerCamelCase and the original proto field names appear in the
// wild, depending on the SDK's JSON printer.
var idFields = map[string]int{
	"traceId":        16,
	"trace_id":       16,
	"spanId":         8,
	"span_id":        8,
	"parentSpanId":   8,
	"parent_span_id": 8,
}

// normalizeJSONIDs rewrites hex trace and span identifiers into the base64 form
// protojson expects for a bytes field.
//
// The OTLP JSON mapping deliberately departs from the protobuf JSON spec here:
// ids are hex strings, not base64. Every browser and edge SDK emits hex, so a
// receiver that only accepts base64 rejects most real OTLP/JSON traffic.
// Values that are already valid base64 of the right length are left alone, so
// both encodings work.
func normalizeJSONIDs(payload []byte) ([]byte, error) {
	var root any
	if err := json.Unmarshal(payload, &root); err != nil {
		return nil, fmt.Errorf("parse OTLP/JSON: %w", err)
	}

	converted := convertIDs(root, 0)

	out, err := json.Marshal(converted)
	if err != nil {
		return nil, fmt.Errorf("re-encode OTLP/JSON: %w", err)
	}
	return out, nil
}

// convertIDs walks the decoded JSON. expectedLen is non-zero when the current
// value sits under an identifier key.
func convertIDs(node any, expectedLen int) any {
	switch value := node.(type) {
	case map[string]any:
		for key, child := range value {
			value[key] = convertIDs(child, idFields[key])
		}
		return value

	case []any:
		for i, child := range value {
			// Array elements inherit the key's expectation: links[].traceId is
			// itself a string, but an array of ids would not be.
			value[i] = convertIDs(child, expectedLen)
		}
		return value

	case string:
		if expectedLen == 0 {
			return value
		}
		return hexToBase64(value, expectedLen)

	default:
		return node
	}
}

func hexToBase64(value string, expectedLen int) string {
	if len(value) != expectedLen*2 {
		// Not hex of the expected width. Most likely already base64; hand it
		// back unchanged and let protojson judge it.
		return value
	}
	raw, err := hex.DecodeString(value)
	if err != nil {
		return value
	}
	return base64.StdEncoding.EncodeToString(raw)
}
