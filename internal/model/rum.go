package model

// Real-user monitoring: what the people using a site waited for.
//
// The browser agent files each page view as a server span of the site's
// service, with the Core Web Vitals as attributes, and each script error as a
// failed span with an exception event. Everything here is read from those.

// RUMFilter selects one window of browser telemetry.
type RUMFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	// AllowedServices is the caller's scope; nil is unrestricted.
	AllowedServices []string
}

// RUMApp is one site that runs the agent.
type RUMApp struct {
	Service    string  `json:"service"`
	Views      uint64  `json:"views"`
	ErrorViews uint64  `json:"error_views"`
	Sessions   uint64  `json:"sessions"`
	ErrorRate  float64 `json:"error_rate"`
}

// Vitals are the 75th percentiles Google's Core Web Vitals are judged at,
// in milliseconds except CLS, which has no unit. Zero means nothing reported
// that vital in the window.
type Vitals struct {
	LCP  float64 `json:"lcp_ms"`
	INP  float64 `json:"inp_ms"`
	CLS  float64 `json:"cls"`
	FCP  float64 `json:"fcp_ms"`
	TTFB float64 `json:"ttfb_ms"`
	// Load is the page load time, full loads only: a soft navigation in a
	// single-page app has no load event to measure.
	LoadP50 float64 `json:"load_p50_ms"`
	LoadP75 float64 `json:"load_p75_ms"`

	Ratings map[string]VitalRating `json:"ratings,omitempty"`
}

// VitalRating is Google's three-way grade.
type VitalRating string

const (
	VitalGood VitalRating = "good"
	VitalMeh  VitalRating = "needs-improvement"
	VitalPoor VitalRating = "poor"
)

// vitalBands are web.dev's thresholds: at or under the first is good, over the
// second is poor.
var vitalBands = map[string][2]float64{
	"lcp":  {2500, 4000},
	"inp":  {200, 500},
	"cls":  {0.1, 0.25},
	"fcp":  {1800, 3000},
	"ttfb": {800, 1800},
}

// Rate grades each vital that has a value.
func (v *Vitals) Rate() {
	values := map[string]float64{"lcp": v.LCP, "inp": v.INP, "cls": v.CLS, "fcp": v.FCP, "ttfb": v.TTFB}
	v.Ratings = map[string]VitalRating{}
	for name, value := range values {
		if value <= 0 {
			continue
		}
		band := vitalBands[name]
		switch {
		case value <= band[0]:
			v.Ratings[name] = VitalGood
		case value <= band[1]:
			v.Ratings[name] = VitalMeh
		default:
			v.Ratings[name] = VitalPoor
		}
	}
}

// RUMPage is one page — a path with its ids collapsed — of one site.
type RUMPage struct {
	Page       string  `json:"page"`
	Views      uint64  `json:"views"`
	ErrorViews uint64  `json:"error_views"`
	Sessions   uint64  `json:"sessions"`
	ErrorRate  float64 `json:"error_rate"`
	Vitals     Vitals  `json:"vitals"`
}

// RUMError is one kind of script error.
type RUMError struct {
	Type     string `json:"type"`
	Message  string `json:"message"`
	Count    uint64 `json:"count"`
	Sessions uint64 `json:"sessions"`
	// Page is where it happened most.
	Page     string `json:"page,omitempty"`
	LastSeen string `json:"last_seen"`
}

// RUMBrowser is one browser family's share and experience.
type RUMBrowser struct {
	Name   string  `json:"name"`
	Mobile bool    `json:"mobile"`
	Views  uint64  `json:"views"`
	LCP    float64 `json:"lcp_ms"`
}

// RUMOverview is one site's window.
type RUMOverview struct {
	Service    string       `json:"service"`
	Views      uint64       `json:"views"`
	ErrorViews uint64       `json:"error_views"`
	Sessions   uint64       `json:"sessions"`
	ErrorRate  float64      `json:"error_rate"`
	Vitals     Vitals       `json:"vitals"`
	Pages      []RUMPage    `json:"pages"`
	Errors     []RUMError   `json:"errors"`
	Browsers   []RUMBrowser `json:"browsers"`
}
