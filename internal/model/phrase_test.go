package model_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// A phrase key the console cannot find renders as the key itself, which on an
// incident page reads as a broken product. Go writes the keys and the console
// owns the words, so this is the one place both sides are checked together.

var (
	literalKey = regexp.MustCompile(`(?:Say|Term)\("((?:say|alert)\.[A-Za-z0-9_.]*[A-Za-z0-9_])"`)
	catalogKey = regexp.MustCompile(`(?m)^\s*'((?:say|alert)\.[^']+)':`)
)

// dynamicKeys are the families Go builds from a value rather than a literal.
func dynamicKeys() []string {
	var keys []string
	for _, t := range []model.EventType{
		model.EventRequest, model.EventSpan, model.EventLog, model.EventError, model.EventDeployment,
		model.EventMetricAnomaly, model.EventDependencyFailure, model.EventTimeout, model.EventDBSlowQuery,
		model.EventPoolExhaustion, model.EventQueueLag, model.EventCacheFailure, model.EventInfraAnomaly,
	} {
		keys = append(keys, "say.event."+string(t))
	}
	for _, s := range []model.AnomalySeverity{model.SeverityLow, model.SeverityMedium, model.SeverityHigh, model.SeverityCritical} {
		keys = append(keys, "say.severity."+string(s))
	}
	for _, f := range []string{"error_rate", "affected_services", "affected_endpoints", "latency_degradation",
		"dependency_criticality", "user_impact", "recovery_outstanding"} {
		keys = append(keys, "say.factor."+f)
	}
	// investigate/service.go's DNA measure names, spaces as underscores.
	for _, m := range []string{"throughput", "p50_latency", "p95_latency", "p99_latency", "error_rate",
		"timeout_rate", "cpu", "memory", "cpu_throttled", "queue_lag", "cache_hit_ratio",
		"dependency_latency", "database_latency", "cache_latency"} {
		keys = append(keys, "say.measure."+m)
	}
	// blastPhrase's suffixes.
	for _, i := range []string{"", ".at", ".anonymous", ".anonymous.at"} {
		keys = append(keys, "say.issue"+i)
	}
	for _, b := range []string{"", ".errors", ".timeouts", ".errorsTimeouts"} {
		keys = append(keys, "say.blast"+b)
	}
	// intelligence/rca/narrative.go: movePhrase's direction and moment, and
	// the change's side of the shift.
	for _, k := range []string{"say.rca.rose", "say.rca.rose.at", "say.rca.fell", "say.rca.fell.at",
		"say.rca.change.earlier", "say.rca.change.later"} {
		keys = append(keys, k)
	}
	// alerting's metricTerm and comparator: "@alert.metric.<metric>" and
	// "@alert.side.<comparator>".
	for _, m := range []string{"latency_p99", "latency_p95", "latency_p50", "error_rate", "rate",
		"slow_share", "stalled_share"} {
		keys = append(keys, "alert.metric."+m)
	}
	keys = append(keys, "alert.side.above", "alert.side.below")
	// causal's summarizeAnomalyPhrase: an anomaly's Unit as "@say.unit.<unit>".
	keys = append(keys, "say.unit.sigma", "say.unit.ratio")
	return keys
}

func TestEveryPhraseKeyIsInEveryCatalogue(t *testing.T) {
	used := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range literalKey.FindAllStringSubmatch(string(src), -1) {
			used[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range dynamicKeys() {
		used[k] = true
	}
	if len(used) < 50 {
		t.Fatalf("found only %d phrase keys; is the scan looking in the right place?", len(used))
	}

	for _, locale := range []string{"en", "uz", "ru"} {
		src, err := os.ReadFile(filepath.Join("..", "..", "web", "console", "src", "i18n", "locales", locale+".ts"))
		if err != nil {
			t.Fatal(err)
		}
		have := map[string]bool{}
		for _, m := range catalogKey.FindAllStringSubmatch(string(src), -1) {
			have[m[1]] = true
		}
		var missing []string
		for k := range used {
			if !have[k] {
				missing = append(missing, k)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			t.Errorf("%s.ts lacks %d phrase keys:\n%s", locale, len(missing), strings.Join(missing, "\n"))
		}
	}
}
