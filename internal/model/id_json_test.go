package model_test

import (
	"encoding/json"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestTraceID_JSONRoundTripsAsHex(t *testing.T) {
	id := model.TraceID{0x4b, 0xf9, 0x2f, 0x35, 0x77, 0xb3, 0x4d, 0xa6,
		0xa3, 0xce, 0x92, 0x9d, 0x0e, 0x0e, 0x47, 0x36}

	encoded, err := json.Marshal(id)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	const want = `"4bf92f3577b34da6a3ce929d0e0e4736"`
	if string(encoded) != want {
		t.Fatalf("Marshal = %s, want %s", encoded, want)
	}

	var back model.TraceID
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back != id {
		t.Errorf("round trip = %s, want %s", back, id)
	}
}

func TestSpanID_JSONRoundTripsAsHex(t *testing.T) {
	id := model.SpanID{0x00, 0xf0, 0x67, 0xaa, 0x0b, 0xa9, 0x02, 0xb7}

	encoded, err := json.Marshal(id)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(encoded) != `"00f067aa0ba902b7"` {
		t.Fatalf("Marshal = %s", encoded)
	}

	var back model.SpanID
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back != id {
		t.Errorf("round trip = %s, want %s", back, id)
	}
}

// A zero id is "no parent", and the console distinguishes a root span by the
// empty string rather than by sixteen zero bytes.
func TestSpanID_ZeroMarshalsAsEmptyString(t *testing.T) {
	encoded, err := json.Marshal(model.SpanID{})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(encoded) != `""` {
		t.Errorf("Marshal = %s, want empty string", encoded)
	}
}

func TestParseTraceID_RejectsMalformedInput(t *testing.T) {
	for name, in := range map[string]string{
		"empty":      "",
		"too short":  "4bf92f35",
		"not hex":    "zzf92f3577b34da6a3ce929d0e0e4736",
		"odd length": "4bf92f3577b34da6a3ce929d0e0e473",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := model.ParseTraceID(in); err == nil {
				t.Errorf("ParseTraceID(%q) returned no error", in)
			}
		})
	}
}

func TestParseTraceID_AcceptsCanonicalHex(t *testing.T) {
	const in = "4bf92f3577b34da6a3ce929d0e0e4736"
	id, err := model.ParseTraceID(in)
	if err != nil {
		t.Fatalf("ParseTraceID: %v", err)
	}
	if id.String() != in {
		t.Errorf("String = %q, want %q", id.String(), in)
	}
}
