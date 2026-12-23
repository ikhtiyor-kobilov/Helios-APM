// Package i18n says the engine's sentences in a language other than English,
// for the readers the console cannot reach: a Telegram chat, a mailbox.
//
// The console owns the words. Its three catalogues
// (web/console/src/i18n/locales) are the only place a translation is written;
// catalog/*.json is the part of them the server speaks — the keys under say.,
// alert., changes. and notify. — exported by
// `make server-catalog` and checked against the console's on every
// `make console-check`, so the two cannot drift.
//
// Say is a port of the console's sayPhrase (web/console/src/i18n/phrase.ts)
// and follows the same conventions for a phrase's values: see model.Phrase.
// Where the console has a reader with a clock, the server does not: a moment
// is written in UTC and says so.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Locale is one of the languages the console speaks.
type Locale string

const (
	EN Locale = "en"
	UZ Locale = "uz"
	RU Locale = "ru"
)

// Locales lists them, the base first.
var Locales = []Locale{EN, UZ, RU}

// Parse reads a locale code, refusing one there is no catalogue for.
func Parse(s string) (Locale, bool) {
	for _, l := range Locales {
		if string(l) == s {
			return l, true
		}
	}
	return "", false
}

//go:embed catalog/*.json
var files embed.FS

var catalogs = load()

func load() map[Locale]map[string]string {
	loaded := make(map[Locale]map[string]string, len(Locales))
	for _, l := range Locales {
		raw, err := files.ReadFile("catalog/" + string(l) + ".json")
		if err != nil {
			panic(fmt.Sprintf("i18n: %s catalogue is not embedded: %v", l, err))
		}
		var c map[string]string
		if err := json.Unmarshal(raw, &c); err != nil {
			panic(fmt.Sprintf("i18n: %s catalogue: %v", l, err))
		}
		loaded[l] = c
	}
	return loaded
}

// template is a key's text in the locale, or in English when the locale's
// catalogue lacks it — a half-translated message is still a message.
func template(l Locale, key string) (string, bool) {
	if t, ok := catalogs[l][key]; ok {
		return t, true
	}
	t, ok := catalogs[EN][key]
	return t, ok
}

// Text is a catalogue entry with its values filled in, formatted by the same
// rules as a phrase's. An unknown key comes back as itself, which is what
// grep finds.
func Text(l Locale, key string, pairs ...any) string {
	return Say(l, model.Say(key, pairs...), key)
}

// Say renders a phrase in the locale, or returns english — the sentence the
// engine wrote beside it — when there is no phrase or its key is unknown.
func Say(l Locale, p *model.Phrase, english string) string {
	if p == nil {
		return english
	}
	// Through JSON once, so a phrase built a moment ago and one read back
	// from the database have the same shape: times are strings, numbers
	// float64, inner phrases maps.
	raw, err := json.Marshal(p)
	if err != nil {
		return english
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return english
	}
	text, ok := say(l, generic)
	if !ok {
		if english != "" {
			return english
		}
		return p.Key
	}
	return text
}

// Value is one number as a phrase writes an argument of that name: "_ns" is a
// time, "_ratio" a percentage, "_rate" a rate, anything else a count.
func Value(l Locale, name string, v float64) string { return formatArg(l, name, v) }

func say(l Locale, phrase map[string]any) (string, bool) {
	key, _ := phrase["key"].(string)
	tmpl, ok := template(l, key)
	if !ok {
		return "", false
	}
	args, _ := phrase["args"].(map[string]any)
	values := make(map[string]string, len(args)*2)
	for name, value := range args {
		text := formatArg(l, name, value)
		values[name] = text
		// `from_ns` is `{from}` in a template; `{ratio_n}` is a multiplier
		// without its sign, for "3 baravar". As in the console.
		if base := unitSuffix.ReplaceAllString(name, ""); base != name {
			if _, taken := args[base]; !taken {
				values[base] = text
			}
			if n, isNumber := value.(float64); isNumber && strings.HasSuffix(name, "_x") {
				values[base+"_n"] = formatNumber(l, n)
			}
		}
	}
	return interpolate(choosePlurals(l, tmpl, args), values), true
}

var (
	unitSuffix  = regexp.MustCompile(`_(ns|ratio|x|rate)$`)
	placeholder = regexp.MustCompile(`\{(\w+)\}`)
	pluralSlot  = regexp.MustCompile(`\{(\w+)\|([^}]*)\}`)
)

func isPhrase(value any) (map[string]any, bool) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	_, ok = m["key"].(string)
	return m, ok
}

func formatArg(l Locale, name string, value any) string {
	if inner, ok := isPhrase(value); ok {
		text, _ := say(l, inner)
		return text
	}
	switch v := value.(type) {
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if inner, ok := isPhrase(item); ok {
				text, _ := say(l, inner)
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "; ")
	case float64:
		switch {
		case strings.HasSuffix(name, "_ns"):
			// A minute or more is said in words (Span), not "3m": Uzbek
			// read that as metres.
			if v >= nsPerMin || strings.HasPrefix(name, "gap") || strings.HasPrefix(name, "lookback") {
				return Span(l, time.Duration(v))
			}
			return decimal(l, formatDurationNs(v))
		case strings.HasSuffix(name, "_ratio"):
			return decimal(l, formatPercent(v))
		case strings.HasSuffix(name, "_x"):
			return formatNumber(l, v) + "×"
		case strings.HasSuffix(name, "_rate"):
			return decimal(l, formatRate(l, v))
		}
		return formatNumber(l, v)
	case string:
		if name == "at" || strings.HasSuffix(name, "_at") {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return Clock(t)
			}
			return v
		}
		if term, ok := strings.CutPrefix(v, "@"); ok {
			if text, found := template(l, term); found {
				return text
			}
			return term
		}
		return v
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return ""
	}
	return fmt.Sprint(value)
}

// interpolate fills `{name}`; a placeholder with no value stays as written.
func interpolate(tmpl string, values map[string]string) string {
	return placeholder.ReplaceAllStringFunc(tmpl, func(whole string) string {
		if v, ok := values[whole[1:len(whole)-1]]; ok {
			return v
		}
		return whole
	})
}

// pluralForms are the forms each language produces, in the order a
// template lists them: `{n|one|other}`, `{n|one|few|many}`.
var pluralForms = map[Locale][]string{
	EN: {"one", "other"},
	UZ: {"other"},
	RU: {"one", "few", "many"},
}

// pluralForm is CLDR's rule for the three languages. Uzbek does not inflect
// a noun after a numeral, so it has one form.
func pluralForm(l Locale, count float64) string {
	n := int64(math.Abs(math.Trunc(count)))
	switch l {
	case RU:
		mod10, mod100 := n%10, n%100
		if mod10 == 1 && mod100 != 11 {
			return "one"
		}
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return "few"
		}
		return "many"
	case UZ:
		return "other"
	}
	if n == 1 {
		return "one"
	}
	return "other"
}

func choosePlurals(l Locale, tmpl string, args map[string]any) string {
	return pluralSlot.ReplaceAllStringFunc(tmpl, func(whole string) string {
		m := pluralSlot.FindStringSubmatch(whole)
		count, ok := args[m[1]].(float64)
		if !ok {
			return whole
		}
		options := strings.Split(m[2], "|")
		index := 0
		for i, form := range pluralForms[l] {
			if form == pluralForm(l, count) {
				index = i
			}
		}
		return options[min(index, len(options)-1)]
	})
}

// Clock is a moment as the server writes it: the reader's clock is not known
// here, so it is UTC and says so.
func Clock(t time.Time) string { return t.UTC().Format("15:04") + " UTC" }

var spanUnits = map[Locale][4]string{
	EN: {"d", "h", "m", "s"},
	UZ: {" kun", " soat", " daqiqa", " soniya"},
	RU: {" д", " ч", " мин", " с"},
}

// Span is a length of time in the reader's words: "3 daqiqa 20 soniya", not
// "3m 20s". Below a second it keeps the unit engineers read in every
// language.
func Span(l Locale, d time.Duration) string {
	if d < time.Second {
		return decimal(l, formatDurationNs(float64(d)))
	}
	units, ok := spanUnits[l]
	if !ok {
		units = spanUnits[EN]
	}
	// Two units at most, the console's formatSpan: past an hour seconds no
	// longer matter, past a day minutes do not.
	two := func(a int64, ua string, b int64, ub string) string {
		if b == 0 {
			return strconv.FormatInt(a, 10) + ua
		}
		return strconv.FormatInt(a, 10) + ua + " " + strconv.FormatInt(b, 10) + ub
	}
	total := int64(math.Round(d.Seconds()))
	if total < 3600 {
		if total < 60 {
			return strconv.FormatInt(total, 10) + units[3]
		}
		return two(total/60, units[2], total%60, units[3])
	}
	if minutes := int64(math.Round(float64(total) / 60)); minutes < 1440 {
		return two(minutes/60, units[1], minutes%60, units[2])
	}
	hours := int64(math.Round(float64(total) / 3600))
	return two(hours/24, units[0], hours%24, units[1])
}

var (
	reasonFailing = regexp.MustCompile(`^failing (.+) of calls, was (.+)$`)
	reasonP95     = regexp.MustCompile(`^p95 (.+), was (.+)$`)
)

// Reason says one of the comparison reasons releases and reports give. They are
// stored as English sentences around two numbers, so they are matched by shape,
// and anything else goes out as written.
func Reason(l Locale, reason string) string {
	if m := reasonFailing.FindStringSubmatch(reason); m != nil {
		return Text(l, "say.reason.failing", "now", measured(l, m[1]), "was", measured(l, m[2]))
	}
	if m := reasonP95.FindStringSubmatch(reason); m != nil {
		return Text(l, "say.reason.p95", "now", measured(l, m[1]), "was", measured(l, m[2]))
	}
	return reason
}

// measured rewrites a number from a stored sentence, "9.06%" or "410ms", the
// way the locale writes it; what is neither stays as it was.
func measured(l Locale, text string) string {
	if percent, ok := strings.CutSuffix(text, "%"); ok {
		if v, err := strconv.ParseFloat(percent, 64); err == nil {
			return Value(l, "_ratio", v/100)
		}
	}
	if d, err := time.ParseDuration(text); err == nil {
		return Value(l, "_ns", float64(d))
	}
	return text
}
