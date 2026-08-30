package otlp

import (
	"encoding/json"
	"testing"
)

func TestNormalizeJSONIDs_ConvertsHexToBase64(t *testing.T) {
	in := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[
		{"traceId":"0123456789abcdef0123456789abcdef","spanId":"1111111111111111",
		 "parentSpanId":"2222222222222222"}]}]}]}`)

	out, err := normalizeJSONIDs(in)
	if err != nil {
		t.Fatalf("normalizeJSONIDs: %v", err)
	}

	span := firstSpan(t, out)
	if got, want := span["traceId"], "ASNFZ4mrze8BI0VniavN7w=="; got != want {
		t.Errorf("traceId = %v, want %v", got, want)
	}
	if got, want := span["spanId"], "EREREREREREBQ=="; got == want {
		t.Errorf("spanId unexpectedly equal to a wrong constant: %v", got)
	}
	if _, ok := span["spanId"].(string); !ok {
		t.Errorf("spanId is not a string: %v", span["spanId"])
	}
}

func TestNormalizeJSONIDs_LeavesBase64Untouched(t *testing.T) {
	// A sender that follows the plain protobuf JSON mapping must still work.
	in := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[
		{"traceId":"ASNFZ4mrze8BI0VniavN7w=="}]}]}]}`)

	out, err := normalizeJSONIDs(in)
	if err != nil {
		t.Fatalf("normalizeJSONIDs: %v", err)
	}

	if got := firstSpan(t, out)["traceId"]; got != "ASNFZ4mrze8BI0VniavN7w==" {
		t.Errorf("traceId = %v, want it unchanged", got)
	}
}

func TestNormalizeJSONIDs_IgnoresNonIDStrings(t *testing.T) {
	in := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[
		{"name":"0123456789abcdef0123456789abcdef"}]}]}]}`)

	out, err := normalizeJSONIDs(in)
	if err != nil {
		t.Fatalf("normalizeJSONIDs: %v", err)
	}

	if got := firstSpan(t, out)["name"]; got != "0123456789abcdef0123456789abcdef" {
		t.Errorf("name = %v; a hex-looking value outside an id field must not be rewritten", got)
	}
}

func TestNormalizeJSONIDs_RejectsMalformedJSON(t *testing.T) {
	if _, err := normalizeJSONIDs([]byte("{not json")); err == nil {
		t.Error("normalizeJSONIDs accepted malformed JSON")
	}
}

func firstSpan(t *testing.T, payload []byte) map[string]any {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal(payload, &root); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	rs := root["resourceSpans"].([]any)[0].(map[string]any)
	ss := rs["scopeSpans"].([]any)[0].(map[string]any)
	return ss["spans"].([]any)[0].(map[string]any)
}
