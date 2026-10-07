package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/code"
	"github.com/helios-io/helios/internal/logs"
	"github.com/helios-io/helios/internal/model"
)

/*
 * "Why did this line get written?"
 *
 * The console sends the line somebody picked; this answers with every fact
 * the stores already hold about where it came from, in the order a person
 * would look for them:
 *
 *   1. the trace the line was written in, and the span its failure started in;
 *   2. the frame of the application's own code in whatever stack trace the
 *      line or that span carries, and a link to it when a repository is
 *      connected;
 *   3. when this shape of line first appeared, and whether it is new;
 *   4. what was deployed or changed shortly before that;
 *   5. which other services were failing at the same moment.
 *
 * Each step is best effort and independent: a line with no trace still has a
 * history, and a store that is down costs its own section, not the answer.
 * The verdict at the top names the most specific of those that was found.
 */

const (
	// rootCauseLookback is how far back the pattern history reaches. A day
	// is enough to tell "new since this morning's deploy" from "always here".
	rootCauseLookback = 24 * time.Hour
	// rootCauseStep buckets that history. 96 buckets over a day.
	rootCauseStep = 15 * time.Minute
	// neighbourWindow is how close in time another service's error has to be
	// to be worth naming beside this one.
	neighbourWindow = 2 * time.Minute
	// changeLead is how long before the first occurrence a change is still a
	// suspect. A deploy rolls out over minutes and a leak takes an hour to
	// bite, so this is generous; the list is ordered by proximity anyway.
	changeLead = 6 * time.Hour
)

type rootCauseRequest struct {
	Timestamp   string            `json:"timestamp"`
	Service     string            `json:"service"`
	Environment string            `json:"environment"`
	TraceID     string            `json:"trace_id"`
	SpanID      string            `json:"span_id"`
	PatternHash string            `json:"pattern_hash"`
	Body        string            `json:"body"`
	Attributes  map[string]string `json:"attributes"`
}

type rootCauseVerdict struct {
	// Kind names which evidence the verdict rests on: "span" (a failed call
	// deeper in the trace), "frame" (a line of application code), "change" (a
	// deploy before the first occurrence), "neighbour" (another service failed
	// first) or "unknown".
	Kind      string `json:"kind"`
	Service   string `json:"service"`
	Operation string `json:"operation,omitempty"`
	Message   string `json:"message,omitempty"`
	// Confidence is low, medium or high, from how direct the evidence is.
	Confidence string `json:"confidence"`
}

type originSpan struct {
	SpanID        string            `json:"span_id"`
	Service       string            `json:"service"`
	Operation     string            `json:"operation"`
	Kind          string            `json:"kind"`
	Start         time.Time         `json:"start"`
	DurationNS    uint64            `json:"duration_ns"`
	StatusMessage string            `json:"status_message,omitempty"`
	HTTPStatus    uint16            `json:"http_status_code,omitempty"`
	DBSystem      string            `json:"db_system,omitempty"`
	DBStatement   string            `json:"db_statement,omitempty"`
	PeerService   string            `json:"peer_service,omitempty"`
	Exception     string            `json:"exception,omitempty"`
	Attributes    map[string]string `json:"attributes,omitempty"`
}

type codePointer struct {
	logs.Frame
	// Source says where the frame came from: "log", "span" or "code_attrs".
	Source     string     `json:"source"`
	Repository string     `json:"repository,omitempty"`
	Links      code.Links `json:"links,omitzero"`
	// Guessed is true when the repository path was inferred by trimming the
	// runtime's own path rather than resolved against an index.
	Guessed bool `json:"guessed,omitempty"`
}

type patternHistory struct {
	FirstSeen time.Time              `json:"first_seen,omitzero"`
	IsNew     bool                   `json:"is_new"`
	Total     uint64                 `json:"total"`
	Step      int                    `json:"step_seconds"`
	Points    []model.LogVolumePoint `json:"points"`
}

type neighbourError struct {
	Service string    `json:"service"`
	Count   int       `json:"count"`
	First   time.Time `json:"first"`
	Sample  string    `json:"sample"`
	Before  bool      `json:"before"`
}

type rootCauseResponse struct {
	Verdict     rootCauseVerdict    `json:"verdict"`
	Origin      *originSpan         `json:"origin,omitempty"`
	Chain       []originSpan        `json:"chain,omitempty"`
	TraceErrors []model.LogLine     `json:"trace_errors,omitempty"`
	Frames      []logs.Frame        `json:"frames,omitempty"`
	Code        *codePointer        `json:"code,omitempty"`
	Pattern     *patternHistory     `json:"pattern,omitempty"`
	Changes     []model.ChangeEvent `json:"changes,omitempty"`
	Neighbours  []neighbourError    `json:"neighbours,omitempty"`
	// Missing names the sections that could not be computed and why, so the
	// console can say "no trace on this line" instead of showing nothing.
	Missing map[string]string `json:"missing,omitempty"`
}

func (s *Server) handleLogRootCause(w http.ResponseWriter, r *http.Request) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		return badRequest("read body: %v", err)
	}
	var req rootCauseRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return badRequest("decode body: %v", err)
	}
	if strings.TrimSpace(req.Service) == "" {
		return badRequest("service is required")
	}
	if err := requireServiceInScope(r, req.Service); err != nil {
		return err
	}
	at := s.now()
	if req.Timestamp != "" {
		parsed, err := parseTime(req.Timestamp)
		if err != nil {
			return badRequest("timestamp: %s", err)
		}
		at = parsed
	}

	ctx := r.Context()
	allowed := principal(r).AllowedServices()
	out := rootCauseResponse{Missing: map[string]string{}}

	// 1. The trace.
	var nearSpan model.SpanID
	if req.SpanID != "" {
		if id, err := model.ParseSpanID(req.SpanID); err == nil {
			nearSpan = id
		}
	}
	var traceID model.TraceID
	if req.TraceID != "" {
		id, err := model.ParseTraceID(req.TraceID)
		if err != nil {
			return badRequest("trace_id: %s", err)
		}
		traceID = id
	}
	if traceID.IsZero() {
		out.Missing["trace"] = "the line carries no trace id"
	} else if s.store == nil {
		out.Missing["trace"] = "this instance has no span store"
	} else if trace, err := s.store.Trace(ctx, traceID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			out.Missing["trace"] = "the trace is no longer in the store"
		} else {
			s.logger.Warn("root cause: trace read failed", "trace_id", req.TraceID, "error", err)
			out.Missing["trace"] = "the trace could not be read"
		}
	} else {
		if allowed != nil {
			if visible, ok := scopeTrace(trace, allowed); ok {
				trace = visible
			} else {
				trace = model.Trace{}
			}
		}
		if origin, ok := logs.FindOrigin(trace.Spans, nearSpan); ok {
			span := toOriginSpan(origin.Span)
			out.Origin = &span
			for _, link := range origin.Chain {
				out.Chain = append(out.Chain, toOriginSpan(link))
			}
		} else {
			out.Missing["origin"] = "no span in the trace failed"
		}
	}

	// The error lines written inside the same trace, oldest first: the first
	// of them is often a better description of the failure than the one that
	// was picked, which is frequently the outermost handler's summary.
	if !traceID.IsZero() && s.logs != nil {
		lines, err := s.logs.Logs(ctx, model.LogFilter{
			Range:           model.TimeRange{From: at.Add(-time.Hour), To: at.Add(time.Hour)},
			TraceID:         traceID,
			MinSeverity:     model.SeverityWarn,
			Limit:           100,
			AllowedServices: allowed,
		})
		if err == nil {
			sort.SliceStable(lines, func(a, b int) bool { return lines[a].Timestamp.Before(lines[b].Timestamp) })
			if len(lines) > 20 {
				lines = lines[:20]
			}
			out.TraceErrors = lines
		}
	}

	// 2. The frame. The line's own stack first, then the origin span's, then
	// the span's code.* attributes, which name a location without a stack.
	frames := logs.ParseFrames(stackText(req.Body, req.Attributes))
	source := "log"
	if len(frames) == 0 && out.Origin != nil {
		frames = logs.ParseFrames(out.Origin.Attributes["exception.stacktrace"])
		source = "span"
	}
	out.Frames = frames
	var culprit logs.Frame
	found := false
	if c, ok := logs.Culprit(frames); ok {
		culprit, found = c, true
	} else if f := codeAttrFrame(req.Attributes); f.File != "" {
		culprit, found, source = f, true, "code_attrs"
	} else if out.Origin != nil {
		if f := codeAttrFrame(out.Origin.Attributes); f.File != "" {
			culprit, found, source = f, true, "code_attrs"
		}
	}
	if found {
		pointer := codePointer{Frame: culprit, Source: source}
		frameService := req.Service
		if source != "log" && out.Origin != nil {
			frameService = out.Origin.Service
		}
		s.linkFrame(r, frameService, &pointer, req.Body)
		out.Code = &pointer
	} else {
		out.Missing["code"] = "no stack trace or code location on the line or its trace"
	}

	// 3. The pattern's history.
	first := at
	if s.logs != nil && req.PatternHash != "" {
		if hash, err := strconv.ParseUint(req.PatternHash, 10, 64); err == nil {
			window := model.TimeRange{From: at.Add(-rootCauseLookback), To: at.Add(rootCauseStep)}
			volume, err := s.logs.LogVolume(ctx, model.LogFilter{
				Range:           window,
				Service:         req.Service,
				Environment:     req.Environment,
				PatternHash:     hash,
				AllowedServices: allowed,
			}, rootCauseStep)
			if err == nil {
				seen, isNew, total := logs.FirstBad(volume.Points)
				out.Pattern = &patternHistory{
					FirstSeen: seen, IsNew: isNew, Total: total,
					Step: int(rootCauseStep.Seconds()), Points: volume.Points,
				}
				if !seen.IsZero() {
					first = seen
				}
			} else {
				s.logger.Warn("root cause: pattern history failed", "error", err)
			}
		}
	}

	// 4. Changes before the first occurrence, nearest first.
	if s.changes != nil {
		services := []string{req.Service}
		if out.Origin != nil && out.Origin.Service != req.Service {
			services = append(services, out.Origin.Service)
		}
		changes, err := s.changes.Changes(ctx, model.ChangeFilter{
			Range:    model.TimeRange{From: first.Add(-changeLead), To: at},
			Services: services,
			Limit:    20,
		})
		if err == nil {
			sort.SliceStable(changes, func(a, b int) bool {
				return absDuration(first.Sub(changes[a].OccurredAt)) < absDuration(first.Sub(changes[b].OccurredAt))
			})
			if len(changes) > 5 {
				changes = changes[:5]
			}
			out.Changes = changes
		}
	} else {
		out.Missing["changes"] = "this instance has no change log"
	}

	// 5. Other services failing at the same moment.
	if s.logs != nil {
		lines, err := s.logs.Logs(ctx, model.LogFilter{
			Range:           model.TimeRange{From: at.Add(-neighbourWindow), To: at.Add(neighbourWindow)},
			Environment:     req.Environment,
			MinSeverity:     model.SeverityError,
			Limit:           500,
			AllowedServices: allowed,
		})
		if err == nil {
			out.Neighbours = neighbours(lines, req.Service, at)
		}
	}

	out.Verdict = verdictFor(req, out, first)
	if len(out.Missing) == 0 {
		out.Missing = nil
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// linkFrame resolves a frame to a file in a connected repository. An index
// lookup is the precise answer; without one the runtime path is trimmed to
// the part that is likely to be repository-relative, and said to be a guess.
func (s *Server) linkFrame(r *http.Request, service string, pointer *codePointer, stack string) {
	if s.codeIntel == nil || pointer.File == "" {
		return
	}
	ctx := r.Context()
	if located, err := s.codeIntel.Locate(ctx, code.LocateRequest{
		Service: service, CodeFile: pointer.File, CodeLine: pointer.Line,
		CodeFunction: pointer.Function, Stack: stack,
	}); err == nil && len(located.Locations) > 0 {
		best := located.Locations[0]
		pointer.Repository = located.Repository.Name
		pointer.Links = located.Repository.LinksFor("", best.File, best.Line, best.Commit)
		return
	}
	repositories, err := s.codeIntel.ListRepositories(ctx)
	if err != nil {
		return
	}
	for _, repo := range repositories {
		if !repo.Serves(service) {
			continue
		}
		pointer.Repository = repo.Name
		pointer.Links = repo.LinksFor("", repoRelative(pointer.File), pointer.Line, "")
		pointer.Guessed = true
		return
	}
}

// repoRelative trims a runtime path to where a repository usually starts:
// the container's work directory and anything before a conventional source
// root. "/usr/src/app/src/orders.ts" becomes "src/orders.ts".
func repoRelative(file string) string {
	file = strings.ReplaceAll(file, "\\", "/")
	for _, prefix := range []string{"webpack://", "file://", "webpack-internal:///"} {
		file = strings.TrimPrefix(file, prefix)
	}
	for _, root := range []string{"/src/", "/app/", "/lib/", "/internal/", "/cmd/", "/pkg/"} {
		if i := strings.Index(file, root); i >= 0 {
			candidate := file[i+1:]
			// "/app/src/x" should keep "src/x", not "app/src/x".
			if root == "/app/" {
				candidate = file[i+len(root):]
			}
			return strings.TrimPrefix(candidate, "./")
		}
	}
	return strings.TrimLeft(file, "./")
}

// stackText gathers every place a stack trace is conventionally put.
func stackText(body string, attributes map[string]string) string {
	parts := []string{body}
	for _, key := range []string{"exception.stacktrace", "error.stack", "stack", "stacktrace", "exception", "err.stack"} {
		if value := attributes[key]; value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, "\n")
}

// codeAttrFrame reads OpenTelemetry's code.* attributes, old and new names.
func codeAttrFrame(attributes map[string]string) logs.Frame {
	pick := func(keys ...string) string {
		for _, key := range keys {
			if value := attributes[key]; value != "" {
				return value
			}
		}
		return ""
	}
	file := pick("code.file.path", "code.filepath")
	if file == "" {
		return logs.Frame{}
	}
	line, _ := strconv.Atoi(pick("code.line.number", "code.lineno"))
	function := pick("code.function.name", "code.function")
	if namespace := attributes["code.namespace"]; namespace != "" && function != "" && !strings.Contains(function, ".") {
		function = namespace + "." + function
	}
	return logs.Frame{File: file, Line: line, Function: function, App: true}
}

func toOriginSpan(span model.TraceSpan) originSpan {
	out := originSpan{
		SpanID: span.SpanID.String(), Service: span.Service, Operation: span.Operation, Kind: span.Kind,
		Start: span.Start, DurationNS: span.DurationNS, StatusMessage: span.StatusMessage,
		HTTPStatus: span.HTTPStatusCode, DBSystem: span.DBSystem, DBStatement: span.DBStatement,
		PeerService: span.PeerService, Attributes: span.Attributes,
	}
	kind, message := span.Attributes["exception.type"], span.Attributes["exception.message"]
	switch {
	case kind != "" && message != "":
		out.Exception = kind + ": " + message
	case message != "":
		out.Exception = message
	case kind != "":
		out.Exception = kind
	}
	return out
}

// neighbours groups the error lines of other services near the moment.
func neighbours(lines []model.LogLine, self string, at time.Time) []neighbourError {
	by := map[string]*neighbourError{}
	for _, line := range lines {
		if line.Service == self {
			continue
		}
		entry := by[line.Service]
		if entry == nil {
			entry = &neighbourError{Service: line.Service, First: line.Timestamp, Sample: line.Body}
			by[line.Service] = entry
		}
		entry.Count++
		if line.Timestamp.Before(entry.First) {
			entry.First, entry.Sample = line.Timestamp, line.Body
		}
	}
	out := make([]neighbourError, 0, len(by))
	for _, entry := range by {
		entry.Before = entry.First.Before(at)
		if len(entry.Sample) > 300 {
			entry.Sample = entry.Sample[:300] + "…"
		}
		out = append(out, *entry)
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].First.Equal(out[b].First) {
			return out[a].First.Before(out[b].First)
		}
		return out[a].Service < out[b].Service
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// verdictFor names the most specific cause the evidence supports.
func verdictFor(req rootCauseRequest, out rootCauseResponse, first time.Time) rootCauseVerdict {
	if out.Origin != nil && (out.Origin.SpanID != req.SpanID || out.Origin.Service != req.Service) {
		message := out.Origin.Exception
		if message == "" {
			message = out.Origin.StatusMessage
		}
		confidence := "high"
		if out.Origin.Service == req.Service {
			confidence = "medium"
		}
		return rootCauseVerdict{
			Kind: "span", Service: out.Origin.Service, Operation: out.Origin.Operation,
			Message: message, Confidence: confidence,
		}
	}
	if out.Code != nil && out.Code.App {
		return rootCauseVerdict{
			Kind: "frame", Service: req.Service, Operation: out.Code.Function,
			Message: out.Code.File + ":" + strconv.Itoa(out.Code.Line), Confidence: "medium",
		}
	}
	if len(out.Changes) > 0 && out.Pattern != nil && out.Pattern.IsNew {
		change := out.Changes[0]
		if !change.OccurredAt.After(first) {
			return rootCauseVerdict{
				Kind: "change", Service: change.Service, Message: change.Label(), Confidence: "medium",
			}
		}
	}
	for _, neighbour := range out.Neighbours {
		if neighbour.Before {
			return rootCauseVerdict{
				Kind: "neighbour", Service: neighbour.Service, Message: neighbour.Sample, Confidence: "low",
			}
		}
	}
	if out.Origin != nil {
		message := out.Origin.Exception
		if message == "" {
			message = out.Origin.StatusMessage
		}
		return rootCauseVerdict{
			Kind: "span", Service: out.Origin.Service, Operation: out.Origin.Operation,
			Message: message, Confidence: "medium",
		}
	}
	if out.Code != nil {
		return rootCauseVerdict{
			Kind: "frame", Service: req.Service, Operation: out.Code.Function,
			Message: out.Code.File + ":" + strconv.Itoa(out.Code.Line), Confidence: "low",
		}
	}
	return rootCauseVerdict{Kind: "unknown", Service: req.Service, Confidence: "low"}
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
