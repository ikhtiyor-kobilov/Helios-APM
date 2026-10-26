package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// captured is one request an on-call API received.
type captured struct {
	method, path, query, auth string
	body                      map[string]any
}

func onCallServer(t *testing.T, status int) (*httptest.Server, *[]captured) {
	t.Helper()
	var got []captured
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization")}
		_ = json.NewDecoder(r.Body).Decode(&c.body)
		got = append(got, c)
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server, &got
}

func firing() Message {
	return Message{
		Title: "CRITICAL · checkout", Headline: "Errors are up", Body: "Error rate is 12%",
		Severity: "critical", URL: "https://helios.example/alerts/abc", DedupKey: "rule:7|checkout",
	}
}

func TestPagerDutyTriggersAndResolvesOnOneDedupKey(t *testing.T) {
	server, got := onCallServer(t, http.StatusAccepted)
	sender := &PagerDutySender{client: server.Client(), endpoint: server.URL + "/v2/enqueue"}
	channel := Channel{Kind: KindPagerDuty, Config: map[string]any{"routing_key": "R0UT1NG"}}

	if err := sender.Send(context.Background(), channel, firing()); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	resolved := firing()
	resolved.Resolved = true
	if err := sender.Send(context.Background(), channel, resolved); err != nil {
		t.Fatalf("resolve: %v", err)
	}

	if len(*got) != 2 {
		t.Fatalf("%d requests, want a trigger and a resolve", len(*got))
	}
	trigger, resolve := (*got)[0].body, (*got)[1].body
	if trigger["routing_key"] != "R0UT1NG" || trigger["event_action"] != "trigger" || trigger["dedup_key"] != "rule:7|checkout" {
		t.Errorf("trigger = %v", trigger)
	}
	payload, _ := trigger["payload"].(map[string]any)
	if payload["severity"] != "critical" || payload["summary"] != "CRITICAL · checkout: Errors are up" {
		t.Errorf("payload = %v", payload)
	}
	if resolve["event_action"] != "resolve" || resolve["dedup_key"] != "rule:7|checkout" {
		t.Errorf("resolve = %v, want the same dedup key closing the incident", resolve)
	}
}

func TestPagerDutyMapsSeveritiesItDoesNotHave(t *testing.T) {
	// PagerDuty knows critical, error, warning and info; HELIOS's info and
	// warning pass through and anything unknown is an error rather than a 400.
	for in, want := range map[string]string{"critical": "critical", "warning": "warning", "info": "info", "": "error"} {
		if got := pagerDutySeverity(in); got != want {
			t.Errorf("pagerDutySeverity(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPagerDutyRefusalIsPermanent(t *testing.T) {
	server, _ := onCallServer(t, http.StatusBadRequest)
	sender := &PagerDutySender{client: server.Client(), endpoint: server.URL}
	err := sender.Send(context.Background(), Channel{Config: map[string]any{"routing_key": "bad"}}, firing())
	if !errors.Is(err, ErrPermanent) {
		t.Fatalf("err = %v, want a permanent failure so it is not retried", err)
	}
	if err := sender.Send(context.Background(), Channel{}, firing()); !errors.Is(err, ErrPermanent) {
		t.Fatalf("no routing key: err = %v, want permanent", err)
	}
}

func TestOpsgenieCreatesAndClosesByAlias(t *testing.T) {
	server, got := onCallServer(t, http.StatusAccepted)
	sender := &OpsgenieSender{client: server.Client(), base: func(string) string { return server.URL }}
	channel := Channel{Kind: KindOpsgenie, Config: map[string]any{"api_key": "G3N1E"}}

	if err := sender.Send(context.Background(), channel, firing()); err != nil {
		t.Fatalf("create: %v", err)
	}
	resolved := firing()
	resolved.Resolved = true
	if err := sender.Send(context.Background(), channel, resolved); err != nil {
		t.Fatalf("close: %v", err)
	}

	create, closing := (*got)[0], (*got)[1]
	if create.path != "/v2/alerts" || create.auth != "GenieKey G3N1E" {
		t.Errorf("create went to %s with %q", create.path, create.auth)
	}
	if create.body["alias"] != "rule:7|checkout" || create.body["priority"] != "P1" || create.body["message"] != "CRITICAL · checkout: Errors are up" {
		t.Errorf("create body = %v", create.body)
	}
	if closing.path != "/v2/alerts/rule:7|checkout/close" || closing.query != "identifierType=alias" {
		t.Errorf("close went to %s?%s, want the alias", closing.path, closing.query)
	}
}

func TestOpsgenieRegionPicksTheHost(t *testing.T) {
	if got := opsgenieBase("eu"); got != "https://api.eu.opsgenie.com" {
		t.Errorf("eu = %s", got)
	}
	if got := opsgenieBase(""); got != "https://api.opsgenie.com" {
		t.Errorf("default = %s", got)
	}
}
