package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/profile"
)

/*
 * Profiling, the latency heatmap and attribute diffing.
 *
 * All three read through PermTelemetryRead and are scoped like everything
 * else: a caller who may not see a service does not see its profiles, its
 * distribution or the attributes that explain it. Profile ingest is
 * PermIngestWrite, the permission a collector's key already carries.
 */

// maxProfileBody bounds an uploaded profile. It is far larger than the JSON
// bodies elsewhere because a heap profile of a large process is megabytes; the
// decoder caps the decompressed size again, so a gzip bomb inside a small
// upload is refused too.
const maxProfileBody = 16 << 20

// defaultProfileType is what an uploader that does not say gets. It is not
// guessed from the payload: pprof records a period type, not the profiler's
// intent, and a heap file whose type is read as "cpu" would be summed with
// real CPU samples.
const defaultProfileType = "cpu"

func (s *Server) analysisRoutes(mux *http.ServeMux) {
	if s.profiles != nil {
		s.route(mux, http.MethodGet, "/api/v1/profiles/types", auth.PermTelemetryRead, s.handleProfileTypes)
		s.route(mux, http.MethodGet, "/api/v1/profiles/flamegraph", auth.PermTelemetryRead, s.handleFlamegraph)
	}
	if s.profileWriter != nil {
		s.route(mux, http.MethodPost, "/api/v1/ingest/profiles", auth.PermIngestWrite, s.handleIngestProfile)
		// Pyroscope's push protocol. Its SDKs append "/ingest" to the server
		// address they are given, so an application points its Pyroscope
		// client at ".../api/v1/ingest/pyroscope" and sends its API key as
		// the auth token — no agent, no sidecar.
		s.route(mux, http.MethodPost, "/api/v1/ingest/pyroscope/ingest", auth.PermIngestWrite, s.handlePyroscopeIngest)
	}
	if s.analysis != nil {
		s.route(mux, http.MethodGet, "/api/v1/analysis/heatmap", auth.PermTelemetryRead, s.handleHeatmap)
		s.route(mux, http.MethodPost, "/api/v1/analysis/attributes", auth.PermTelemetryRead, s.handleAttributeDiff)
	}
}

// --- profiles ---------------------------------------------------------------

func (s *Server) handleProfileTypes(w http.ResponseWriter, r *http.Request) error {
	filter, err := profileFilter(r, s.now())
	if err != nil {
		return err
	}

	types, err := s.profiles.ProfileTypes(r.Context(), filter)
	if err != nil {
		return err
	}
	if types == nil {
		types = []model.ProfileTypeSummary{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range": filter.Range,
		"types": types,
	})
	return nil
}

func (s *Server) handleFlamegraph(w http.ResponseWriter, r *http.Request) error {
	filter, err := profileFilter(r, s.now())
	if err != nil {
		return err
	}
	if filter.Service == "" {
		return badRequest("service is required: a flamegraph of every service at once is a picture of nothing")
	}

	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	filter.Limit = limit

	graph, err := s.profiles.Flamegraph(r.Context(), filter)
	if err != nil {
		return err
	}
	if graph.Rows == nil {
		graph.Rows = []model.FlameRow{}
	}

	writeJSON(w, http.StatusOK, graph)
	return nil
}

func profileFilter(r *http.Request, now time.Time) (model.ProfileFilter, error) {
	q := r.URL.Query()
	window, err := parseTimeRange(q, now)
	if err != nil {
		return model.ProfileFilter{}, err
	}
	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return model.ProfileFilter{}, err
		}
	}

	return model.ProfileFilter{
		Range:           window,
		Service:         q.Get("service"),
		Environment:     q.Get("env"),
		ProfileType:     q.Get("type"),
		SampleType:      q.Get("sample_type"),
		AllowedServices: principal(r).AllowedServices(),
	}, nil
}

// handleIngestProfile accepts a pprof file.
//
// The service, environment and profile type are query parameters rather than
// anything read out of the payload: pprof describes what was measured and
// never who measured it, and guessing would attribute a profile to the wrong
// service exactly when it matters.
func (s *Server) handleIngestProfile(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	service := q.Get("service")
	if service == "" {
		return badRequest("service is required")
	}
	// A key scoped to two services must not be able to write a third one's
	// profile: an unscoped write would let a compromised agent forge another
	// team's data, and the read side would have no way to tell.
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	profileType := q.Get("type")
	if profileType == "" {
		profileType = defaultProfileType
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProfileBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return badRequest("profile is larger than the %d byte limit", maxProfileBody)
		}
		return badRequest("body: %s", err)
	}
	if len(body) == 0 {
		return badRequest("a pprof profile is required in the request body")
	}

	decoded, err := profile.Decode(body)
	if err != nil {
		// The sender is a profiler, not a person: the message says what was
		// wrong with the bytes so a broken agent is debuggable from its own
		// logs.
		return badRequest("%s", err)
	}

	samples := profile.Flatten(decoded, profile.Meta{
		Service:     service,
		Version:     q.Get("version"),
		Environment: q.Get("env"),
		Type:        profileType,
		Received:    s.now(),
	})

	if err := s.profileWriter.WriteProfiles(r.Context(), samples); err != nil {
		return err
	}

	types := make([]string, 0, len(decoded.SampleTypes))
	for _, vt := range decoded.SampleTypes {
		types = append(types, vt.String())
	}

	// 202 rather than 201: the rows are written, but nothing about them is
	// addressable, and the profiler has no use for a location header.
	writeJSON(w, http.StatusAccepted, map[string]any{
		"service":      service,
		"profile_type": profileType,
		"samples":      len(samples),
		"sample_types": types,
	})
	return nil
}

// handlePyroscopeIngest accepts an upload in Pyroscope's push protocol.
//
// The profile is either a pprof file — the body, or the "profile" part of a
// multipart form, which is how the Go, Node and .NET clients send it — or
// collapsed stacks with a count per line, which is how the Python and Ruby
// clients send theirs.
func (s *Server) handlePyroscopeIngest(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service, profileType, labels := profile.PyroscopeName(q.Get("name"))
	if service == "" {
		return badRequest("name is required: Pyroscope sends it as app.type{labels}")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	body, err := pyroscopeBody(w, r)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return badRequest("the upload carries no profile")
	}

	meta := profile.Meta{
		Service:     service,
		Version:     firstNonEmpty(labels["version"], labels["service_version"]),
		Environment: firstNonEmpty(labels["env"], labels["environment"], labels["deployment.environment"]),
		Type:        profileType,
		Received:    profile.UnixOrNow(q.Get("until"), s.now()),
	}

	var samples []model.ProfileSample
	format := strings.ToLower(q.Get("format"))
	switch format {
	case "", "pprof":
		decoded, err := profile.Decode(body)
		if err != nil {
			if format == "" {
				// An untyped upload that is not pprof is the collapsed
				// format, which is what Pyroscope's default always was.
				samples, err = pyroscopeFolded(body, meta, q)
				if err != nil {
					return badRequest("%s", err)
				}
				break
			}
			return badRequest("%s", err)
		}
		samples = profile.Flatten(decoded, meta)
		// A client that sends one heap file per measurement names the
		// measurement in the suffix; keeping the other three would count the
		// same allocations four times.
		if suffix := nameSuffix(q.Get("name")); suffix != "" {
			kept := samples[:0]
			matched := false
			for _, sample := range samples {
				if sample.SampleType == suffix {
					kept, matched = append(kept, sample), true
				}
			}
			if matched {
				samples = kept
			}
		}
	case "folded", "lines", "collapsed":
		samples, err = pyroscopeFolded(body, meta, q)
		if err != nil {
			return badRequest("%s", err)
		}
	default:
		return badRequest("format %q is not supported; send pprof or folded stacks", format)
	}

	for i := range samples {
		if len(labels) == 0 {
			break
		}
		merged := make(map[string]string, len(samples[i].Labels)+len(labels))
		for k, v := range samples[i].Labels {
			merged[k] = v
		}
		for k, v := range labels {
			merged[k] = v
		}
		samples[i].Labels = merged
	}

	if len(samples) > 0 {
		if err := s.profileWriter.WriteProfiles(r.Context(), samples); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service": service, "profile_type": profileType, "samples": len(samples),
	})
	return nil
}

// pyroscopeBody reads the profile out of a raw body or a multipart form.
func pyroscopeBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limited := http.MaxBytesReader(w, r.Body, maxProfileBody)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = limited
		if err := r.ParseMultipartForm(maxProfileBody); err != nil {
			return nil, badRequest("multipart: %s", err)
		}
		file, _, err := r.FormFile("profile")
		if err != nil {
			return nil, badRequest("multipart: the form has no \"profile\" part")
		}
		defer file.Close()
		return io.ReadAll(file)
	}
	body, err := io.ReadAll(limited)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, badRequest("profile is larger than the %d byte limit", maxProfileBody)
		}
		return nil, badRequest("body: %s", err)
	}
	return body, nil
}

// pyroscopeFolded reads collapsed stacks. CPU counts are samples taken at
// sampleRate Hz and are turned into nanoseconds, so a Python flamegraph and
// a Go one are read on the same axis.
func pyroscopeFolded(body []byte, meta profile.Meta, q url.Values) ([]model.ProfileSample, error) {
	sampleType, unit := "samples", "count"
	switch q.Get("units") {
	case "objects":
		sampleType, unit = "alloc_objects", "count"
	case "bytes":
		sampleType, unit = "alloc_space", "bytes"
	case "goroutines":
		sampleType, unit = "goroutine", "count"
	}
	samples, err := profile.ParseFolded(body, meta, sampleType, unit)
	if err != nil {
		return nil, err
	}
	if meta.Type == "cpu" && (q.Get("units") == "" || q.Get("units") == "samples") {
		rate, _ := strconv.ParseInt(q.Get("sampleRate"), 10, 64)
		if rate <= 0 {
			rate = 100
		}
		step := int64(time.Second) / rate
		for i := range samples {
			samples[i].SampleType, samples[i].SampleUnit = "cpu", "nanoseconds"
			samples[i].Value *= step
		}
	}
	return samples, nil
}

func nameSuffix(name string) string {
	if open := strings.IndexByte(name, '{'); open >= 0 {
		name = name[:open]
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		return name[dot+1:]
	}
	return ""
}

// --- heatmap ----------------------------------------------------------------

func (s *Server) handleHeatmap(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	// The step is optional here in a way it is not for a line chart: the
	// heatmap picks a column width from the range when none is given, because
	// its resolution is a drawing decision and not a query the caller made.
	var step time.Duration
	if q.Get("step") != "" {
		if step, err = parseStep(q); err != nil {
			return err
		}
	}

	exemplars, err := parseInt(q, "exemplars")
	if err != nil {
		return err
	}

	onlyErrors := false
	if raw := q.Get("status"); raw != "" {
		status, err := parseStatus(q)
		if err != nil {
			return err
		}
		onlyErrors = status == model.StatusFilterError
	}

	heatmap, err := s.analysis.Heatmap(r.Context(), model.HeatmapFilter{
		Range:           window,
		Service:         q.Get("service"),
		Operation:       q.Get("operation"),
		Environment:     q.Get("env"),
		OnlyErrors:      onlyErrors,
		Step:            step,
		Exemplars:       exemplars,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if heatmap.Cells == nil {
		heatmap.Cells = []model.HeatmapCell{}
	}

	writeJSON(w, http.StatusOK, heatmap)
	return nil
}

// --- attribute diffing ------------------------------------------------------

// diffBody is the posted comparison. It is a POST because the request carries
// two populations, each with its own window and duration band; the same thing
// as a query string would be unreadable in a browser's address bar and in a
// log line.
type diffBody struct {
	// The top-level fields are defaults for both sides, so the common case —
	// one service, one window, split by a duration threshold — is three
	// numbers rather than two full population objects.
	Service     string     `json:"service"`
	Operation   string     `json:"operation"`
	Environment string     `json:"env"`
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`

	Selection populationBody `json:"selection"`
	Baseline  populationBody `json:"baseline"`

	TopValues int `json:"top_values"`
	Limit     int `json:"limit"`
}

type populationBody struct {
	Service     string     `json:"service"`
	Operation   string     `json:"operation"`
	Environment string     `json:"env"`
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`

	MinDurationNS int64 `json:"min_duration_ns"`
	MaxDurationNS int64 `json:"max_duration_ns"`
	OnlyErrors    bool  `json:"only_errors"`
}

func (s *Server) handleAttributeDiff(w http.ResponseWriter, r *http.Request) error {
	var body diffBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return badRequest("a selection and a baseline are required in the request body")
		}
		return badRequest("body: %s", err)
	}

	defaultRange, err := defaultDiffRange(body, s.now())
	if err != nil {
		return err
	}

	selection, err := body.Selection.population(body, defaultRange)
	if err != nil {
		return err
	}
	baseline, err := body.Baseline.population(body, defaultRange)
	if err != nil {
		return err
	}

	// Two identical populations produce a table of zeros, which reads as "the
	// slow requests are not different" rather than as "you did not describe a
	// selection".
	if selection == baseline {
		return badRequest("the selection and the baseline are the same population: split them by duration, status or window")
	}

	for _, name := range []string{selection.Service, baseline.Service} {
		if name == "" {
			continue
		}
		if err := requireServiceInScope(r, name); err != nil {
			return err
		}
	}

	result, err := s.analysis.AttributeDiff(r.Context(), model.AttributeDiffFilter{
		Selection:       selection,
		Baseline:        baseline,
		TopValues:       body.TopValues,
		Limit:           body.Limit,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if result.Attributes == nil {
		result.Attributes = []model.AttributeDiff{}
	}

	writeJSON(w, http.StatusOK, result)
	return nil
}

func defaultDiffRange(body diffBody, now time.Time) (model.TimeRange, error) {
	window := model.TimeRange{From: now.Add(-defaultWindow), To: now}
	if body.From != nil {
		window.From = *body.From
	}
	if body.To != nil {
		window.To = *body.To
	}
	if !window.To.After(window.From) {
		return model.TimeRange{}, badRequest("to must be after from")
	}
	return window, nil
}

// population resolves one side against the shared defaults.
func (p populationBody) population(body diffBody, defaultRange model.TimeRange) (model.SpanPopulation, error) {
	window := defaultRange
	if p.From != nil {
		window.From = *p.From
	}
	if p.To != nil {
		window.To = *p.To
	}
	if !window.To.After(window.From) {
		return model.SpanPopulation{}, badRequest("to must be after from")
	}

	if p.MinDurationNS < 0 || p.MaxDurationNS < 0 {
		return model.SpanPopulation{}, badRequest("durations must not be negative")
	}
	if p.MaxDurationNS > 0 && p.MinDurationNS >= p.MaxDurationNS {
		return model.SpanPopulation{}, badRequest("min_duration_ns must be below max_duration_ns")
	}

	out := model.SpanPopulation{
		Range:         window,
		Service:       body.Service,
		Operation:     body.Operation,
		Environment:   body.Environment,
		MinDurationNS: p.MinDurationNS,
		MaxDurationNS: p.MaxDurationNS,
		OnlyErrors:    p.OnlyErrors,
	}
	if p.Service != "" {
		out.Service = p.Service
	}
	if p.Operation != "" {
		out.Operation = p.Operation
	}
	if p.Environment != "" {
		out.Environment = p.Environment
	}
	return out, nil
}
