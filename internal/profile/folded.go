package profile

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// ParseFolded reads the collapsed-stack format: one stack per line, frames
// root first separated by semicolons, then a space and a count.
//
//	main;handle;place;query 42
//
// It is what py-spy, rbspy, async-profiler's collapsed output and Pyroscope's
// "folded" and "lines" uploads all send.
func ParseFolded(data []byte, meta Meta, sampleType, unit string) ([]model.ProfileSample, error) {
	ts := meta.Received.UTC()
	if sampleType == "" {
		sampleType = "samples"
	}
	if unit == "" {
		unit = "count"
	}
	out := []model.ProfileSample{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		cut := strings.LastIndexByte(line, ' ')
		if cut <= 0 {
			return nil, fmt.Errorf("profile: line %d has no count", lineNo)
		}
		value, err := strconv.ParseInt(strings.TrimSpace(line[cut+1:]), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("profile: line %d: count %q is not a number", lineNo, line[cut+1:])
		}
		if value == 0 {
			continue
		}
		stack := strings.Split(line[:cut], ";")
		frames := stack[:0]
		for _, frame := range stack {
			if frame = strings.TrimSpace(frame); frame != "" {
				frames = append(frames, frame)
			}
		}
		if len(frames) == 0 {
			continue
		}
		out = append(out, model.ProfileSample{
			Timestamp: ts, ServiceName: meta.Service, ServiceVersion: meta.Version,
			DeploymentEnv: meta.Environment, ProfileType: meta.Type,
			SampleType: sampleType, SampleUnit: unit,
			Stack: append([]string(nil), frames...), Value: value,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	return out, nil
}

// PyroscopeName splits Pyroscope's application name into the service, the
// profile type and the labels: "checkout.cpu{env=prod,version=1.2}".
//
// The suffix after the last dot is the profile type when it is one Pyroscope
// clients send; otherwise the whole name is the service and the type is cpu,
// which is what an untyped upload has always been.
func PyroscopeName(name string) (service, profileType string, labels map[string]string) {
	labels = map[string]string{}
	if open := strings.IndexByte(name, '{'); open >= 0 {
		body := strings.TrimSuffix(name[open+1:], "}")
		name = name[:open]
		for _, pair := range strings.Split(body, ",") {
			key, value, ok := strings.Cut(pair, "=")
			if ok && strings.TrimSpace(key) != "" {
				labels[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	service, profileType = name, "cpu"
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		if kind, ok := pyroscopeTypes[name[dot+1:]]; ok {
			service, profileType = name[:dot], kind
		}
	}
	return strings.TrimSpace(service), profileType, labels
}

// pyroscopeTypes maps the suffixes Pyroscope clients append to the profile
// types this store files them under.
var pyroscopeTypes = map[string]string{
	"cpu":            "cpu",
	"itimer":         "cpu",
	"wall":           "wall",
	"alloc_objects":  "heap",
	"alloc_space":    "heap",
	"inuse_objects":  "heap",
	"inuse_space":    "heap",
	"goroutines":     "goroutine",
	"goroutine":      "goroutine",
	"mutex_count":    "mutex",
	"mutex_duration": "mutex",
	"block_count":    "block",
	"block_duration": "block",
	"lock_count":     "mutex",
	"lock_duration":  "mutex",
	"exceptions":     "exceptions",
}

// UnixOrNow reads a Pyroscope from/until parameter, seconds since the epoch.
func UnixOrNow(raw string, now time.Time) time.Time {
	if raw == "" {
		return now
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 {
		return now
	}
	// Some clients send nanoseconds.
	if seconds > 1e12 {
		return time.Unix(0, seconds)
	}
	return time.Unix(seconds, 0)
}
