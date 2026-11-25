package alerting_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
)

// The console says an alert in the reader's language from its phrase; the
// English summary stays for the messages a channel sends.
func TestABreachCarriesItsSentenceForTheConsole(t *testing.T) {
	rule := thresholdRule()
	breach := rule.Evaluate(alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}, at(0))

	if breach.Phrase == nil || breach.Phrase.Key != "alert.threshold" {
		t.Fatalf("phrase = %+v, want alert.threshold", breach.Phrase)
	}
	args := breach.Phrase.Args
	if args["metric"] != "@alert.metric.latency_p99" || args["side"] != "@alert.side.above" {
		t.Errorf("terms = %v, %v; want catalogue terms", args["metric"], args["side"])
	}
	// Raw nanoseconds under a name that says so: the reader's language
	// formats them, with its own decimal mark.
	if args["value_ns"] != float64(900*time.Millisecond) || args["threshold_ns"] == nil {
		t.Errorf("args = %v, want value_ns and threshold_ns", args)
	}

	state := rule.Step(alerting.State{}, breach, at(0)).State
	if state.SummaryPhrase != breach.Phrase || state.Summary == "" {
		t.Errorf("state = %q / %+v, want both the sentence and its phrase kept", state.Summary, state.SummaryPhrase)
	}
}

func TestAHeartbeatSaysHowLongItHasBeenSilent(t *testing.T) {
	rule := alerting.Rule{ID: 2, Name: "checkout alive", Kind: alerting.KindHeartbeat, Service: "checkout", Enabled: true,
		Definition: alerting.Definition{StaleAfterSeconds: 300}}
	breach := rule.Evaluate(alerting.Sample{Service: "checkout", LastSeen: at(0)}, at(12))
	if breach.Phrase == nil || breach.Phrase.Key != "alert.heartbeat" {
		t.Fatalf("phrase = %+v, want alert.heartbeat", breach.Phrase)
	}
	if breach.Phrase.Args["silent_ns"] != float64(12*time.Minute) {
		t.Errorf("silent = %v, want twelve minutes in nanoseconds", breach.Phrase.Args["silent_ns"])
	}
}
