package otlp

import (
	"errors"
	"net/http"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// SignalRUM marks what the real-user-monitoring door accepted: spans and
// events from people's browsers and phones. It is its own signal because
// discovery must not read it as a service answering requests: a site nobody
// visits at night is quiet, not down, and gets no heartbeat rule.
const SignalRUM Signal = "rum"

// ReadBody reads an OTLP/HTTP request body up to limit bytes, inflating gzip.
// It is the receiver's own reader, exported for the RUM door so both apply one
// definition of "too large".
func ReadBody(req *http.Request, limit int64) ([]byte, error) { return readBody(req, limit) }

// IsBodyTooLarge reports whether ReadBody refused a body for its size.
func IsBodyTooLarge(err error) bool {
	var tooLarge *bodyTooLargeError
	return errors.As(err, &tooLarge)
}

// Unmarshal decodes an OTLP export request, JSON or protobuf. JSON carries
// trace and span ids as hex, as OTLP/JSON specifies, not the base64 protojson
// expects.
func Unmarshal(body []byte, isJSON bool, msg proto.Message) error {
	if !isJSON {
		return proto.Unmarshal(body, msg)
	}
	normalized, err := normalizeJSONIDs(body)
	if err != nil {
		return err
	}
	return (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(normalized, msg)
}
