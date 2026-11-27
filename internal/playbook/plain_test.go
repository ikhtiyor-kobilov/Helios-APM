package playbook

import (
	"reflect"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// A user read "ECONNREFUSED connect ECONNREFUSED ?.?.?.?:?" on a card and
// asked what it meant. The code has one meaning, and the row recorded who was
// called and at which address: that is a sentence, with nothing guessed.
func TestPlainFailureSaysWhatTheCodeMeansWithWhatWasRecorded(t *testing.T) {
	cases := []struct {
		name                         string
		typ, message, sample, target string
		want                         *model.Phrase
	}{
		{
			name: "node refused, prod runbook-web",
			typ:  "ECONNREFUSED", message: "connect ECONNREFUSED ?.?.?.?:?", sample: "connect ECONNREFUSED 10.0.3.9:4000",
			target: "api:4000/api/health/report",
			want:   model.Say("say.failure.refused.at", "target", "api:4000", "address", "10.0.3.9:4000"),
		},
		{
			name: "node name that did not resolve, prod runbook-web",
			typ:  "ENOTFOUND", message: "getaddrinfo ENOTFOUND api", target: "api:4000/api/health/report",
			want: model.Say("say.failure.not_found", "host", "api"),
		},
		{
			name: "go refused, no target",
			typ:  "*net.OpError", message: "dial tcp ?.?.?.?:?: connect: connection refused", sample: "dial tcp 10.0.3.9:4000: connect: connection refused",
			want: model.Say("say.failure.refused", "target", "10.0.3.9:4000"),
		},
		{
			name: "go lookup",
			typ:  "*net.OpError", message: "dial tcp: lookup payments on ?.?.?.?:?: no such host", sample: "dial tcp: lookup payments on 127.0.0.11:53: no such host",
			want: model.Say("say.failure.not_found", "host", "payments"),
		},
		{
			name:    "python requests names host and port",
			typ:     "requests.exceptions.ConnectionError",
			message: "HTTPConnectionPool(host='api', port=?): Max retries exceeded with url: /x (Caused by NewConnectionError('[Errno ?] Connection refused'))",
			sample:  "HTTPConnectionPool(host='api', port=4000): Max retries exceeded with url: /x (Caused by NewConnectionError('[Errno 111] Connection refused'))",
			want:    model.Say("say.failure.refused", "target", "api:4000"),
		},
		{
			name: "same address as the target is said once",
			typ:  "ECONNREFUSED", message: "connect ECONNREFUSED ?.?.?.?:?", sample: "connect ECONNREFUSED 10.0.3.9:4000",
			target: "10.0.3.9:4000/x",
			want:   model.Say("say.failure.refused", "target", "10.0.3.9:4000"),
		},
		{
			name: "nothing recorded about the other side",
			typ:  "ConnectionRefusedError", message: "[Errno ?] Connection refused", sample: "[Errno 111] Connection refused",
			want: model.Say("say.failure.refused", "target", "@say.failure.peer"),
		},
		{
			name: "reset",
			typ:  "ECONNRESET", message: "read ECONNRESET", target: "api:4000/x",
			want: model.Say("say.failure.reset", "target", "api:4000"),
		},
		{
			name: "connect timeout",
			typ:  "ETIMEDOUT", message: "connect ETIMEDOUT ?.?.?.?:?", sample: "connect ETIMEDOUT 1.2.3.4:443", target: "pay.example:443/v1",
			want: model.Say("say.failure.connect_timeout.at", "target", "pay.example:443", "address", "1.2.3.4:443"),
		},
		{
			name: "dns did not answer",
			typ:  "EAI_AGAIN", message: "getaddrinfo EAI_AGAIN db", target: "db:5432",
			want: model.Say("say.failure.dns_timeout", "host", "db"),
		},
		{name: "a read timeout is not a connect timeout", typ: "ETIMEDOUT", message: "read ETIMEDOUT", want: nil},
		{name: "fetch failed names no code", typ: "TypeError", message: "fetch failed", target: "api", want: nil},
		{name: "a bug is not a network failure", typ: "ZeroDivisionError", message: "division by zero", want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := PlainFailure(c.typ, c.message, c.sample, c.target)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
