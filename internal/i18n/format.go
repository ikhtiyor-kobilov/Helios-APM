package i18n

import (
	"math"
	"strconv"
	"strings"
)

// The console's number formats (web/console/src/lib/format.ts), so a value
// reads the same in a message as on the page it links to.

const (
	nsPerUS  = 1e3
	nsPerMS  = 1e6
	nsPerS   = 1e9
	nsPerMin = 60 * nsPerS
)

// formatDurationNs is a duration under a minute at three significant figures;
// formatArg says a longer one with Span, in words.
func formatDurationNs(ns float64) string {
	switch {
	case math.IsNaN(ns) || math.IsInf(ns, 0) || ns < 0:
		return "—"
	case ns == 0:
		return "0"
	case ns < nsPerUS:
		return strconv.FormatFloat(math.Round(ns), 'f', -1, 64) + " ns"
	case ns < nsPerMS:
		return trim(ns/nsPerUS) + " µs"
	case ns < nsPerS:
		return trim(ns/nsPerMS) + " ms"
	}
	return trim(ns/nsPerS) + " s"
}

// rateUnits are a rate's time units in the reader's words, as the console's
// PER table writes them: an Uzbek alert said "30/min" beside "4,1σ".
var rateUnits = map[Locale][4]string{
	EN: {"/s", "/min", "/h", "/d"},
	UZ: {"/s", "/daq", "/soat", "/kun"},
	RU: {"/с", "/мин", "/ч", "/д"},
}

func formatRate(l Locale, perSec float64) string {
	per, ok := rateUnits[l]
	if !ok {
		per = rateUnits[EN]
	}
	switch {
	case math.IsNaN(perSec) || math.IsInf(perSec, 0) || perSec < 0:
		return "—"
	case perSec == 0:
		return "0" + per[0]
	// Below one a second the unit grows instead of the decimals.
	case perSec < 1.0/3600:
		if perSec*86400 < 0.05 {
			return "<0.1" + per[3]
		}
		return trimFixed(perSec*86400) + per[3]
	case perSec < 1.0/60:
		return trimFixed(perSec*3600) + per[2]
	case perSec < 1:
		return trimFixed(perSec*60) + per[1]
	case perSec < 10:
		return strconv.FormatFloat(perSec, 'f', 2, 64) + per[0]
	case perSec < 1000:
		return strconv.FormatFloat(perSec, 'f', 1, 64) + per[0]
	}
	return formatCount(perSec) + per[0]
}

func formatCount(n float64) string {
	switch {
	case n < 1000:
		return itoa(math.Round(n))
	case n < 1e6:
		return trim(n/1e3) + "k"
	case n < 1e9:
		return trim(n/1e6) + "M"
	}
	return trim(n/1e9) + "B"
}

func formatPercent(fraction float64) string {
	if math.IsNaN(fraction) || math.IsInf(fraction, 0) || fraction < 0 {
		return "—"
	}
	pct := fraction * 100
	switch {
	case pct == 0:
		return "0%"
	case pct < 0.01:
		return "<0.01%"
	case pct < 1:
		return trimZeros(pct, 2) + "%"
	case pct < 10:
		return trimZeros(pct, 1) + "%"
	}
	return itoa(math.Round(pct)) + "%"
}

// numberMarks are each locale's decimal mark and digit-group separator, as
// the console's toLocaleString writes them.
var numberMarks = map[Locale][2]string{
	EN: {".", ","},
	UZ: {",", " "},
	RU: {",", " "},
}

// decimal gives a value the formatters above wrote ("1.2 s", "4.6%") the
// locale's decimal mark, as the console does: an Uzbek message said
// "1.2 s" beside "4,1σ".
func decimal(l Locale, text string) string {
	marks, ok := numberMarks[l]
	if !ok || marks[0] == "." {
		return text
	}
	return strings.Replace(text, ".", marks[0], 1)
}

// formatNumber is a count with at most one decimal, grouped and marked the
// locale's way: 1,234.5 · 1 234,5.
func formatNumber(l Locale, n float64) string {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	marks, ok := numberMarks[l]
	if !ok {
		marks = numberMarks[EN]
	}
	rounded := math.Round(n*10) / 10
	sign := ""
	if rounded < 0 {
		sign, rounded = "-", -rounded
	}
	whole, fraction, _ := strings.Cut(strconv.FormatFloat(rounded, 'f', -1, 64), ".")

	var grouped strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteString(marks[1])
		}
		grouped.WriteRune(digit)
	}
	if fraction != "" {
		return sign + grouped.String() + marks[0] + fraction
	}
	return sign + grouped.String()
}

// trim keeps two decimals below ten, one below a hundred, none above, and no
// trailing zeros.
func trim(v float64) string {
	decimals := 0
	switch {
	case v < 10:
		decimals = 2
	case v < 100:
		decimals = 1
	}
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', decimals, 64), 64)
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// trimZeros is a number at so many decimals, without the zeros at its end: in
// a sentence "0.10%" says no more than "0.1%". The console keeps them, for the
// columns they line up in.
func trimZeros(n float64, decimals int) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', decimals, 64), "0"), ".")
}

func trimFixed(n float64) string {
	if n < 10 {
		return strings.TrimSuffix(strconv.FormatFloat(n, 'f', 1, 64), ".0")
	}
	return itoa(math.Round(n))
}

func itoa(n float64) string { return strconv.FormatFloat(n, 'f', 0, 64) }
