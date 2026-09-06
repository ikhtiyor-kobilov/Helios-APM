// Package profile decodes pprof profiles into flat, storable stacks.
//
// HELIOS reads pprof rather than the experimental OTLP profiles signal because
// pprof is what every runtime already writes, and it decodes the format itself
// rather than importing github.com/google/pprof: that module carries a symbol
// server, a browser UI and a disassembler for the sake of one protobuf
// message. What is needed here is a reader over protowire — which is already
// an indirect dependency — plus the table resolution below.
//
// The output is deliberately not a tree. A tree is smaller and cannot be
// merged without application code; flat stacks aggregate with a GROUP BY, so
// the flamegraph, the top-functions table and a diff between two windows are
// all the same query with a different grouping.
package profile

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// maxDecodedBytes bounds a decompressed profile. Real CPU profiles are tens of
// kilobytes and the largest heap profiles seen in practice are a few megabytes;
// the limit exists so a gzip bomb costs a bounded read rather than the
// collector's memory.
const maxDecodedBytes = 32 << 20

// ValueType is one measurement a profile carries: what is counted, and in what
// unit ("samples"/"count", "cpu"/"nanoseconds", "inuse_space"/"bytes").
type ValueType struct {
	Type string `json:"type"`
	Unit string `json:"unit"`
}

func (v ValueType) String() string { return v.Type + "/" + v.Unit }

// Sample is one stack with one value per profile sample type.
type Sample struct {
	// Stack is root first, leaf last — the order a flamegraph is drawn in.
	// pprof stores the reverse, and inlined frames are expanded so a profile
	// blames the function that ran rather than the one that survived
	// inlining.
	Stack  []string
	Values []int64
	Labels map[string]string
}

// Profile is a decoded pprof payload.
type Profile struct {
	SampleTypes []ValueType
	Samples     []Sample
	PeriodType  ValueType
	Period      int64
	// Time is when the profile was collected and Duration how long it ran.
	// Both are zero in profiles that are a snapshot rather than a window —
	// heap and goroutine, for instance.
	Time     time.Time
	Duration time.Duration
}

// field numbers of the pprof Profile message and its children.
const (
	fieldSampleType = 1
	fieldSample     = 2
	fieldLocation   = 4
	fieldFunction   = 5
	fieldStringTab  = 6
	fieldTimeNanos  = 9
	fieldDurationNS = 10
	fieldPeriodType = 11
	fieldPeriod     = 12
)

// Decode reads a pprof profile, gzipped or not.
//
// Everything is parsed into index form first and resolved against the string
// table afterwards, because the tables are not required to precede the rows
// that reference them and real writers do not agree on the order.
func Decode(data []byte) (*Profile, error) {
	if len(data) == 0 {
		return nil, errors.New("profile: empty input")
	}

	raw, err := decompress(data)
	if err != nil {
		return nil, err
	}

	var (
		p          Profile
		strTab     []string
		rawSamples []rawSample
		locations  = map[uint64][]rawLine{}
		addresses  = map[uint64]uint64{}
		functions  = map[uint64]rawFunction{}
		types      []rawValueType
		periodType rawValueType
	)

	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return nil, fmt.Errorf("profile: %w", protowire.ParseError(n))
		}
		raw = raw[n:]

		switch {
		case num == fieldSampleType && typ == protowire.BytesType:
			msg, n := consumeMessage(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: sample_type: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			vt, err := parseValueType(msg)
			if err != nil {
				return nil, err
			}
			types = append(types, vt)

		case num == fieldSample && typ == protowire.BytesType:
			msg, n := consumeMessage(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: sample: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			s, err := parseSample(msg)
			if err != nil {
				return nil, err
			}
			rawSamples = append(rawSamples, s)

		case num == fieldLocation && typ == protowire.BytesType:
			msg, n := consumeMessage(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: location: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			id, addr, lines, err := parseLocation(msg)
			if err != nil {
				return nil, err
			}
			locations[id] = lines
			addresses[id] = addr

		case num == fieldFunction && typ == protowire.BytesType:
			msg, n := consumeMessage(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: function: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			id, fn, err := parseFunction(msg)
			if err != nil {
				return nil, err
			}
			functions[id] = fn

		case num == fieldStringTab && typ == protowire.BytesType:
			s, n := protowire.ConsumeBytes(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: string_table: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			strTab = append(strTab, string(s))

		case num == fieldTimeNanos && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: time_nanos: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			if v > 0 {
				p.Time = time.Unix(0, int64(v)).UTC()
			}

		case num == fieldDurationNS && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: duration_nanos: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			p.Duration = time.Duration(v)

		case num == fieldPeriodType && typ == protowire.BytesType:
			msg, n := consumeMessage(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: period_type: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			periodType, err = parseValueType(msg)
			if err != nil {
				return nil, err
			}

		case num == fieldPeriod && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: period: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
			p.Period = int64(v)

		default:
			n := protowire.ConsumeFieldValue(num, typ, raw)
			if n < 0 {
				return nil, fmt.Errorf("profile: %w", protowire.ParseError(n))
			}
			raw = raw[n:]
		}
	}

	return resolve(&p, strTab, types, periodType, rawSamples, locations, addresses, functions)
}

type rawValueType struct{ typ, unit int64 }

type rawLine struct {
	function uint64
	line     int64
}

type rawFunction struct{ name, filename int64 }

type rawLabel struct {
	key, str, num, numUnit int64
}

type rawSample struct {
	locations []uint64
	values    []int64
	labels    []rawLabel
}

// resolve turns index-form rows into strings, and is where every reference is
// checked. A profile that points outside its own tables is refused rather than
// rendered with holes: a flamegraph with a missing frame is read as a fact
// about the program.
func resolve(
	p *Profile,
	strTab []string,
	types []rawValueType,
	periodType rawValueType,
	samples []rawSample,
	locations map[uint64][]rawLine,
	addresses map[uint64]uint64,
	functions map[uint64]rawFunction,
) (*Profile, error) {
	str := func(i int64) (string, error) {
		if i < 0 || i >= int64(len(strTab)) {
			return "", fmt.Errorf("profile: string index %d out of range (%d entries)", i, len(strTab))
		}
		return strTab[i], nil
	}

	for _, vt := range types {
		typ, err := str(vt.typ)
		if err != nil {
			return nil, err
		}
		unit, err := str(vt.unit)
		if err != nil {
			return nil, err
		}
		p.SampleTypes = append(p.SampleTypes, ValueType{Type: typ, Unit: unit})
	}
	if periodType != (rawValueType{}) {
		typ, err := str(periodType.typ)
		if err != nil {
			return nil, err
		}
		unit, err := str(periodType.unit)
		if err != nil {
			return nil, err
		}
		p.PeriodType = ValueType{Type: typ, Unit: unit}
	}

	// Frames are resolved once per location: a hot leaf appears in thousands
	// of samples, and formatting it every time is the decoder's whole cost.
	frames := make(map[uint64][]string, len(locations))
	for id, lines := range locations {
		resolved := make([]string, 0, len(lines))
		// pprof stores lines leaf first; the stack is emitted root first.
		for i := len(lines) - 1; i >= 0; i-- {
			fn, ok := functions[lines[i].function]
			if !ok {
				return nil, fmt.Errorf("profile: line references unknown function %d", lines[i].function)
			}
			name, err := str(fn.name)
			if err != nil {
				return nil, err
			}
			file, err := str(fn.filename)
			if err != nil {
				return nil, err
			}
			resolved = append(resolved, frame(name, file, lines[i].line))
		}
		if len(resolved) == 0 {
			resolved = append(resolved, unsymbolised(addresses[id]))
		}
		frames[id] = resolved
	}

	p.Samples = make([]Sample, 0, len(samples))
	for _, s := range samples {
		if len(s.values) != len(p.SampleTypes) {
			return nil, fmt.Errorf("profile: sample has %d values for %d sample types",
				len(s.values), len(p.SampleTypes))
		}

		stack := make([]string, 0, len(s.locations))
		// Sample locations are leaf first as well.
		for i := len(s.locations) - 1; i >= 0; i-- {
			f, ok := frames[s.locations[i]]
			if !ok {
				return nil, fmt.Errorf("profile: sample references unknown location %d", s.locations[i])
			}
			stack = append(stack, f...)
		}

		var labels map[string]string
		for _, l := range s.labels {
			key, err := str(l.key)
			if err != nil {
				return nil, err
			}
			value := ""
			switch {
			case l.str != 0:
				if value, err = str(l.str); err != nil {
					return nil, err
				}
			default:
				// A numeric label carries its own unit; keeping them as text
				// means one label map instead of two, and nothing downstream
				// does arithmetic on a label.
				value = strconv.FormatInt(l.num, 10)
				if l.numUnit != 0 {
					unit, err := str(l.numUnit)
					if err != nil {
						return nil, err
					}
					value += unit
				}
			}
			if labels == nil {
				labels = make(map[string]string, len(s.labels))
			}
			labels[key] = value
		}

		p.Samples = append(p.Samples, Sample{Stack: stack, Values: s.values, Labels: labels})
	}

	return p, nil
}

// frame renders one source location the way the console displays it.
func frame(name, file string, line int64) string {
	switch {
	case name == "" && file == "":
		return "unknown"
	case file == "":
		return name
	case line > 0:
		return name + " (" + file + ":" + strconv.FormatInt(line, 10) + ")"
	default:
		return name + " (" + file + ")"
	}
}

func unsymbolised(addr uint64) string {
	if addr == 0 {
		return "unknown"
	}
	return "0x" + strconv.FormatUint(addr, 16)
}

func parseValueType(msg []byte) (rawValueType, error) {
	var vt rawValueType
	err := eachField(msg, "value_type", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			vt.typ = int64(v)
			return n, nil
		case num == 2 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			vt.unit = int64(v)
			return n, nil
		}
		return protowire.ConsumeFieldValue(num, typ, b), nil
	})
	return vt, err
}

func parseSample(msg []byte) (rawSample, error) {
	var s rawSample
	err := eachField(msg, "sample", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		switch {
		// Repeated scalars may arrive packed or one tag per value; both are
		// valid protobuf and both are seen in the wild.
		case num == 1 && typ == protowire.BytesType:
			packed, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return n, nil
			}
			for len(packed) > 0 {
				v, k := protowire.ConsumeVarint(packed)
				if k < 0 {
					return k, nil
				}
				s.locations = append(s.locations, v)
				packed = packed[k:]
			}
			return n, nil
		case num == 1 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			s.locations = append(s.locations, v)
			return n, nil
		case num == 2 && typ == protowire.BytesType:
			packed, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return n, nil
			}
			for len(packed) > 0 {
				v, k := protowire.ConsumeVarint(packed)
				if k < 0 {
					return k, nil
				}
				s.values = append(s.values, int64(v))
				packed = packed[k:]
			}
			return n, nil
		case num == 2 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			s.values = append(s.values, int64(v))
			return n, nil
		case num == 3 && typ == protowire.BytesType:
			sub, n := consumeMessage(b)
			if n < 0 {
				return n, nil
			}
			l, err := parseLabel(sub)
			if err != nil {
				return n, err
			}
			s.labels = append(s.labels, l)
			return n, nil
		}
		return protowire.ConsumeFieldValue(num, typ, b), nil
	})
	return s, err
}

func parseLabel(msg []byte) (rawLabel, error) {
	var l rawLabel
	err := eachField(msg, "label", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		if typ != protowire.VarintType {
			return protowire.ConsumeFieldValue(num, typ, b), nil
		}
		v, n := protowire.ConsumeVarint(b)
		switch num {
		case 1:
			l.key = int64(v)
		case 2:
			l.str = int64(v)
		case 3:
			l.num = int64(v)
		case 4:
			l.numUnit = int64(v)
		}
		return n, nil
	})
	return l, err
}

func parseLocation(msg []byte) (id, address uint64, lines []rawLine, err error) {
	err = eachField(msg, "location", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			id = v
			return n, nil
		case num == 3 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			address = v
			return n, nil
		case num == 4 && typ == protowire.BytesType:
			sub, n := consumeMessage(b)
			if n < 0 {
				return n, nil
			}
			l, err := parseLine(sub)
			if err != nil {
				return n, err
			}
			lines = append(lines, l)
			return n, nil
		}
		return protowire.ConsumeFieldValue(num, typ, b), nil
	})
	return id, address, lines, err
}

func parseLine(msg []byte) (rawLine, error) {
	var l rawLine
	err := eachField(msg, "line", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		if typ != protowire.VarintType {
			return protowire.ConsumeFieldValue(num, typ, b), nil
		}
		v, n := protowire.ConsumeVarint(b)
		switch num {
		case 1:
			l.function = v
		case 2:
			l.line = int64(v)
		}
		return n, nil
	})
	return l, err
}

func parseFunction(msg []byte) (id uint64, fn rawFunction, err error) {
	err = eachField(msg, "function", func(num protowire.Number, typ protowire.Type, b []byte) (int, error) {
		if typ != protowire.VarintType {
			return protowire.ConsumeFieldValue(num, typ, b), nil
		}
		v, n := protowire.ConsumeVarint(b)
		switch num {
		case 1:
			id = v
		case 2:
			fn.name = int64(v)
		case 4:
			fn.filename = int64(v)
		}
		return n, nil
	})
	return id, fn, err
}

// eachField walks a message, handing each field to fn, which returns how many
// bytes it consumed. A negative count is a parse error, reported with the
// message name so a malformed profile says where it went wrong.
func eachField(msg []byte, what string, fn func(protowire.Number, protowire.Type, []byte) (int, error)) error {
	for len(msg) > 0 {
		num, typ, n := protowire.ConsumeTag(msg)
		if n < 0 {
			return fmt.Errorf("profile: %s: %w", what, protowire.ParseError(n))
		}
		msg = msg[n:]

		used, err := fn(num, typ, msg)
		if err != nil {
			return err
		}
		if used < 0 {
			return fmt.Errorf("profile: %s: %w", what, protowire.ParseError(used))
		}
		msg = msg[used:]
	}
	return nil
}

// consumeMessage returns a length-delimited submessage and the bytes it took.
func consumeMessage(b []byte) ([]byte, int) {
	msg, n := protowire.ConsumeBytes(b)
	return msg, n
}

// decompress transparently un-gzips, since a profiler writes gzip and a curl
// pipeline sometimes does not.
func decompress(data []byte) ([]byte, error) {
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		if len(data) > maxDecodedBytes {
			return nil, fmt.Errorf("profile: too large: %d bytes", len(data))
		}
		return data, nil
	}

	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("profile: gzip: %w", err)
	}
	defer zr.Close()

	// One byte past the limit is read so the difference between "exactly at
	// the limit" and "truncated here" is decidable.
	raw, err := io.ReadAll(io.LimitReader(zr, maxDecodedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("profile: gzip: %w", err)
	}
	if len(raw) > maxDecodedBytes {
		return nil, fmt.Errorf("profile: too large: over %d bytes decompressed", maxDecodedBytes)
	}
	return raw, nil
}
