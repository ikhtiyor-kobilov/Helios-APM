package model

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// ParseTraceID decodes the canonical 32-character hex form of a trace id.
func ParseTraceID(s string) (TraceID, error) {
	var id TraceID
	if err := parseHexID(s, id[:]); err != nil {
		return TraceID{}, fmt.Errorf("trace id %q: %w", s, err)
	}
	return id, nil
}

// ParseSpanID decodes the canonical 16-character hex form of a span id.
func ParseSpanID(s string) (SpanID, error) {
	var id SpanID
	if err := parseHexID(s, id[:]); err != nil {
		return SpanID{}, fmt.Errorf("span id %q: %w", s, err)
	}
	return id, nil
}

func parseHexID(s string, dst []byte) error {
	if len(s) != hex.EncodedLen(len(dst)) {
		return fmt.Errorf("want %d hex characters, got %d", hex.EncodedLen(len(dst)), len(s))
	}
	if _, err := hex.Decode(dst, []byte(s)); err != nil {
		return err
	}
	return nil
}

// MarshalJSON encodes the id as canonical hex.
//
// Without this a [16]byte marshals as a JSON array of numbers, which no
// tracing tool on the other end would recognise as a trace id.
func (t TraceID) MarshalJSON() ([]byte, error) { return marshalHexID(t[:]) }

func (t *TraceID) UnmarshalJSON(data []byte) error {
	return unmarshalHexID(data, t[:], func(s string) error {
		_, err := ParseTraceID(s)
		return err
	})
}

func (s SpanID) MarshalJSON() ([]byte, error) { return marshalHexID(s[:]) }

func (s *SpanID) UnmarshalJSON(data []byte) error {
	return unmarshalHexID(data, s[:], func(v string) error {
		_, err := ParseSpanID(v)
		return err
	})
}

// marshalHexID renders a zero id as the empty string. A root span has no
// parent, and "" says that far more clearly than sixteen zero characters.
func marshalHexID(b []byte) ([]byte, error) {
	if allZero(b) {
		return []byte(`""`), nil
	}
	out := make([]byte, 0, hex.EncodedLen(len(b))+2)
	out = append(out, '"')
	out = hex.AppendEncode(out, b)
	return append(out, '"'), nil
}

func unmarshalHexID(data []byte, dst []byte, validate func(string) error) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s == "" {
		clear(dst)
		return nil
	}
	if err := validate(s); err != nil {
		return err
	}
	_, err := hex.Decode(dst, []byte(s))
	return err
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
