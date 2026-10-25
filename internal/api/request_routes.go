package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// handleRequestSummary breaks a window's requests down into the grades an
// operator acts on — normal, slow, very slow, stalled, failed — and the HTTP
// classes and swallowed exceptions beside them, with a series for the chart
// and the problems behind the bad counts.
//
// It is what the map's side panel and the charts on the overview read, so one
// read answers "how many", "since when" and "which ones" for the same window.
func (s *Server) handleRequestSummary(w http.ResponseWriter, r *http.Request) error {
	f, err := s.requestFilter(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("step") != "" {
		step, err := parseStep(r.URL.Query())
		if err != nil {
			return err
		}
		if err := checkBuckets(f.Range, step); err != nil {
			return err
		}
		f.Step = step
	}
	// compare is how far back the comparison window is, in seconds; 0 turns
	// it off. Absent is the window before.
	if raw := r.URL.Query().Get("compare"); raw != "" {
		seconds, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || seconds < 0 {
			return badRequest("compare: %q is not a number of seconds", raw)
		}
		if seconds == 0 {
			f.CompareOffset = -1
		} else {
			f.CompareOffset = time.Duration(seconds) * time.Second
		}
	}

	summary, err := s.store.RequestSummary(r.Context(), f)
	if err != nil {
		return err
	}
	if summary.Series == nil {
		summary.Series = []model.RequestBucket{}
	}
	if summary.Problems == nil {
		summary.Problems = []model.RequestProblem{}
	}
	writeJSON(w, http.StatusOK, summary)
	return nil
}

// handleRequests lists the requests of one category: the slow ones longest
// first, everything else newest first. A click on a count, or on a bucket of a
// chart, lands here with the bucket as the window.
func (s *Server) handleRequests(w http.ResponseWriter, r *http.Request) error {
	f, err := s.requestFilter(r)
	if err != nil {
		return err
	}
	category := r.URL.Query().Get("category")
	if category != "" && !model.IsRequestCategory(category) {
		return badRequest("category: %q is not one of %s", category, strings.Join(model.RequestCategories, ", "))
	}
	f.Category = category
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	f.Limit = limit

	requests, err := s.store.Requests(r.Context(), f)
	if err != nil {
		return err
	}
	if requests == nil {
		requests = []model.RequestSample{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": f.Range, "requests": requests})
	return nil
}

// requestFilter reads what both request endpoints share. Each named service
// must be the caller's: one outside the scope is a 404, as it is everywhere a
// service is named, rather than a smaller answer claiming to be the whole.
func (s *Server) requestFilter(r *http.Request) (model.RequestFilter, error) {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return model.RequestFilter{}, err
	}

	var services []string
	for _, name := range strings.Split(q.Get("services"), ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if err := requireServiceInScope(r, name); err != nil {
			return model.RequestFilter{}, err
		}
		services = append(services, name)
	}

	thresholds, err := s.staticThresholds(r.Context())
	if err != nil {
		return model.RequestFilter{}, err
	}
	var collect []string
	if s.settings != nil {
		settings, err := s.settings.Settings(r.Context())
		if err != nil {
			return model.RequestFilter{}, err
		}
		collect = settings.DataCollectors
	}
	return model.RequestFilter{
		Range:           window,
		Environment:     q.Get("env"),
		Services:        services,
		Operation:       q.Get("operation"),
		Entry:           q.Get("entry") == "1" || q.Get("entry") == "true",
		AllowedServices: principal(r).AllowedServices(),
		Thresholds:      thresholds,
		Attributes:      attributePairs(q, "attr"),
		Collect:         collect,
	}, nil
}
