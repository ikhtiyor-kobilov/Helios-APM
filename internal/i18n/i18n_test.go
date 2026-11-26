package i18n

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The catalogues under test are small and written here, so a test reads as
// the sentence it checks rather than as a key into a 300-line file.
func withCatalogs(t *testing.T, c map[Locale]map[string]string) {
	t.Helper()
	saved := catalogs
	catalogs = c
	t.Cleanup(func() { catalogs = saved })
}

func TestSayFillsATemplateInTheReadersLanguage(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{
		EN: {"alert.heartbeat": "No telemetry for {silent_ns} (allowed {allowed_ns})"},
		UZ: {"alert.heartbeat": "{silent} davomida telemetriya yoʻq (ruxsat {allowed})"},
	})
	p := model.Say("alert.heartbeat", "silent_ns", float64(3*time.Minute), "allowed_ns", float64(2*time.Second))

	if got := Say(EN, p, ""); got != "No telemetry for 3m (allowed 2 s)" {
		t.Errorf("en = %q", got)
	}
	if got := Say(UZ, p, ""); got != "3 daqiqa davomida telemetriya yoʻq (ruxsat 2 s)" {
		t.Errorf("uz = %q", got)
	}
}

func TestSayFormatsEachValueByItsName(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{
		EN: {
			"k":      "{share} · {times_x} · {times_n} · {calls_rate} · {at} · {count} · {gap_ns} · {lookback_ns} · {metric}",
			"t.term": "p99 latency",
		},
		RU: {"t.term": "задержка p99"},
	})
	at := time.Date(2026, 10, 31, 17, 13, 5, 0, time.UTC)
	p := model.Say("k", "share_ratio", 0.124, "times_x", 3.25, "calls_rate", 0.5, "at", at,
		"count", 1234.56, "gap_ns", float64(3*time.Hour+20*time.Minute), "lookback_ns", float64(90*time.Second),
		"metric", model.Term("t.term"))

	want := "12% · 3.3× · 3.3 · 30/min · 17:13 UTC · 1,234.6 · 3h 20m · 1m 30s · p99 latency"
	if got := Say(EN, p, ""); got != want {
		t.Errorf("en\n got %q\nwant %q", got, want)
	}
	// Russian: its own term, its own decimal comma and digit grouping, its own
	// units on a long span.
	want = "12% · 3,3× · 3,3 · 30/мин · 17:13 UTC · 1 234,6 · 3 ч 20 мин · 1 мин 30 с · задержка p99"
	if got := Say(RU, p, ""); got != want {
		t.Errorf("ru\n got %q\nwant %q", got, want)
	}
}

// A value with a unit takes the locale's decimal mark too: an Uzbek alert
// said "1.2 s" beside "4,1σ".
func TestSayWritesTheDecimalMarkOnEveryUnit(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{
		EN: {"k": "{p99_ns} · {share_ratio} · {calls_rate} · {brief_ns}"},
	})
	p := model.Say("k", "p99_ns", 1.2e9, "share_ratio", 0.046, "calls_rate", 2.5, "brief_ns", 42.7e6)
	if got, want := Say(UZ, p, ""), "1,2 s · 4,6% · 2,50/s · 42,7 ms"; got != want {
		t.Errorf("uz\n got %q\nwant %q", got, want)
	}
	if got, want := Say(EN, p, ""), "1.2 s · 4.6% · 2.50/s · 42.7 ms"; got != want {
		t.Errorf("en\n got %q\nwant %q", got, want)
	}
	// The rate's unit is the reader's word too (an Uzbek alert said "30/min").
	q := model.Say("k", "p99_ns", 1.2e9, "share_ratio", 0.046, "calls_rate", 0.5, "brief_ns", 42.7e6)
	if got, want := Say(UZ, q, ""), "1,2 s · 4,6% · 30/daq · 42,7 ms"; got != want {
		t.Errorf("uz rate\n got %q\nwant %q", got, want)
	}
	if got, want := formatRate(RU, 1.0/86400/100), "<0.1/д"; got != want {
		t.Errorf("ru daily rate = %q, want %q", got, want)
	}
	if got := Span(RU, 42*time.Millisecond+500*time.Microsecond); got != "42,5 ms" {
		t.Errorf("ru span = %q", got)
	}
}

func TestSayChoosesTheWordByTheCount(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{
		EN: {"n": "{n} {n|alert|alerts}"},
		RU: {"n": "{n} {n|алерт|алерта|алертов}"},
		UZ: {"n": "{n} ta alert"},
	})
	for _, c := range []struct {
		locale Locale
		n      int
		want   string
	}{
		{EN, 1, "1 alert"}, {EN, 3, "3 alerts"},
		{RU, 1, "1 алерт"}, {RU, 3, "3 алерта"}, {RU, 5, "5 алертов"}, {RU, 11, "11 алертов"}, {RU, 21, "21 алерт"},
		{UZ, 5, "5 ta alert"},
	} {
		if got := Say(c.locale, model.Say("n", "n", c.n), ""); got != c.want {
			t.Errorf("%s %d = %q, want %q", c.locale, c.n, got, c.want)
		}
	}
}

func TestSayRendersASentenceInsideASentence(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{
		EN: {"outer": "Because {why}.", "inner": "{service} is slow", "list": "{items}"},
	})
	inner := model.Say("inner", "service", "checkout")
	if got := Say(EN, model.Say("outer", "why", inner), ""); got != "Because checkout is slow." {
		t.Errorf("nested = %q", got)
	}
	list := []model.Phrase{*inner, *model.Say("inner", "service", "cart")}
	if got := Say(EN, model.Say("list", "items", list), ""); got != "checkout is slow; cart is slow" {
		t.Errorf("list = %q", got)
	}
}

func TestSayReadsAPhraseThatWentThroughTheDatabase(t *testing.T) {
	// An alert's summary_phrase is stored as JSONB and read back: the times
	// are strings, the numbers float64, the inner phrases maps.
	withCatalogs(t, map[Locale]map[string]string{
		EN: {"outer": "{why} since {at}", "inner": "{share_ratio} failed"},
	})
	original := model.Say("outer", "why", model.Say("inner", "share_ratio", 0.5),
		"at", time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC))
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var stored model.Phrase
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if got := Say(EN, &stored, ""); got != "50% failed since 03:04 UTC" {
		t.Errorf("stored = %q", got)
	}
}

func TestSayFallsBackToEnglishThenToTheSentenceBeside(t *testing.T) {
	withCatalogs(t, map[Locale]map[string]string{EN: {"only.en": "In English"}})
	if got := Say(UZ, model.Say("only.en"), ""); got != "In English" {
		t.Errorf("missing translation = %q, want the English template", got)
	}
	if got := Say(UZ, model.Say("nowhere"), "the engine's own words"); got != "the engine's own words" {
		t.Errorf("unknown key = %q, want the English sentence", got)
	}
	if got := Say(UZ, nil, "plain"); got != "plain" {
		t.Errorf("nil phrase = %q", got)
	}
}

func TestSpanSaysADurationInWords(t *testing.T) {
	for _, c := range []struct {
		locale Locale
		d      time.Duration
		want   string
	}{
		{EN, 65 * time.Minute, "1h 5m"},
		{UZ, 65 * time.Minute, "1 soat 5 daqiqa"},
		{RU, 45 * time.Second, "45 с"},
		{UZ, 2 * time.Hour, "2 soat"},
		{EN, time.Hour + 30*time.Second, "1h 1m"},
		{UZ, 26 * time.Hour, "1 kun 2 soat"},
		{RU, 48*time.Hour + 10*time.Minute, "2 д"},
		{EN, 59*time.Minute + 59*time.Second, "59m 59s"},
	} {
		if got := Span(c.locale, c.d); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.locale, c.d, got, c.want)
		}
	}
}

func TestParseKnowsTheThreeLocales(t *testing.T) {
	for _, s := range []string{"en", "uz", "ru"} {
		if _, ok := Parse(s); !ok {
			t.Errorf("Parse(%q) refused", s)
		}
	}
	if _, ok := Parse("de"); ok {
		t.Error("Parse accepted a language there is no catalogue for")
	}
}

func TestTheEmbeddedCataloguesLoad(t *testing.T) {
	for _, l := range Locales {
		if len(catalogs[l]) < 100 {
			t.Errorf("%s catalogue has %d keys; is catalog/%s.json generated?", l, len(catalogs[l]), l)
		}
	}
}
