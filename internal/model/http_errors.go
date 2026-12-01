package model

import (
	"fmt"
	"strconv"
	"strings"
)

// HTTPErrorRange is the HTTP response statuses that make a server span an
// error, as a classic APM's error detection counts them.
//
// OpenTelemetry leaves a server span's status unset for a 4xx: the client
// sent something wrong, the server did its job. a classic APM counts a business
// transaction that answered 400 to 505 as an error, because a user who got a
// 404 or a 401 did not get what they came for, and a jump in them is often
// the first sign of a broken release (a removed route, an expired key). Helios
// follows a classic APM by default; a status that is expected is taken back out
// with an error rule (`404`, `4xx`), as a classic APM lets a code be disabled.
//
// The zero value counts nothing: OpenTelemetry's own statuses stand.
type HTTPErrorRange struct {
	Lo, Hi uint16
}

// DefaultHTTPErrorRange is a classic APM's default: 400 to 505.
var DefaultHTTPErrorRange = HTTPErrorRange{Lo: 400, Hi: 505}

// ErrorDetectedAttribute marks a span whose error status Helios set, and
// says from what: a trace still shows that the SDK did not call it failed.
const ErrorDetectedAttribute = "helios.error.detected"

// ParseHTTPErrorRange reads `400-505`, one status (`500`), or `off`. Empty is
// the default.
func ParseHTTPErrorRange(s string) (HTTPErrorRange, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return DefaultHTTPErrorRange, nil
	case "off", "none":
		return HTTPErrorRange{}, nil
	}
	from, to, found := strings.Cut(s, "-")
	if !found {
		to = from
	}
	lo, errLo := strconv.ParseUint(strings.TrimSpace(from), 10, 16)
	hi, errHi := strconv.ParseUint(strings.TrimSpace(to), 10, 16)
	if errLo != nil || errHi != nil || lo < 400 || hi > 599 || lo > hi {
		return HTTPErrorRange{}, fmt.Errorf("%q is not a status range from 400 to 599, such as 400-505, or off", s)
	}
	return HTTPErrorRange{Lo: uint16(lo), Hi: uint16(hi)}, nil
}

// String is the range as ParseHTTPErrorRange reads it.
func (r HTTPErrorRange) String() string {
	if r.Hi == 0 {
		return "off"
	}
	return fmt.Sprintf("%d-%d", r.Lo, r.Hi)
}

// Apply marks, in place, every server span that answered a status in the
// range and whose status the SDK left unset. A span the application marked
// OK is left alone: that is the application saying the answer was right. It
// returns how many it changed.
func (r HTTPErrorRange) Apply(spans []Span) int {
	if r.Hi == 0 {
		return 0
	}
	changed := 0
	for i := range spans {
		span := &spans[i]
		if span.Kind != KindServer || span.StatusCode != StatusUnset || span.HTTPStatusCode < r.Lo || span.HTTPStatusCode > r.Hi {
			continue
		}
		span.StatusCode = StatusError
		if span.Attributes == nil {
			span.Attributes = make(map[string]string, 1)
		}
		span.Attributes[ErrorDetectedAttribute] = "http_status"
		changed++
	}
	return changed
}
