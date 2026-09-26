package action_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/action"
)

func TestSendSignsWhatItPosts(t *testing.T) {
	var got action.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !action.Verify("s3cret", r.Header.Get(action.TimestampHeader), body, r.Header.Get(action.SignatureHeader)) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("job 4812 queued\n"))
	}))
	defer srv.Close()

	d := &action.Dispatcher{URL: srv.URL, Secret: "s3cret", Now: func() time.Time { return time.Unix(1_800_000_000, 0) }}
	res, err := d.Send(context.Background(), action.Request{
		ID: "a1", IncidentID: 7, PlaybookID: "db-pool", Kind: "step",
		Step: &action.Step{Order: 2, Action: "raise the pool size"}, RequestedBy: "ops@example.com",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !res.Accepted() || res.Body != "job 4812 queued" {
		t.Fatalf("result = %+v", res)
	}
	if got.IncidentID != 7 || got.Step == nil || got.Step.Action != "raise the pool size" {
		t.Fatalf("the endpoint received %+v", got)
	}
}

func TestVerifyRefusesATamperedBody(t *testing.T) {
	sig := "sha256=" + action.Sign("k", "100", []byte(`{"a":1}`))
	if action.Verify("k", "100", []byte(`{"a":2}`), sig) {
		t.Fatal("a changed body verified")
	}
	if action.Verify("k", "101", []byte(`{"a":1}`), sig) {
		t.Fatal("a changed timestamp verified: the request could be replayed")
	}
	if !action.Verify("k", "100", []byte(`{"a":1}`), sig) {
		t.Fatal("the genuine request did not verify")
	}
}

// An action is not retried. Running "restart" twice because the first answer
// was a 502 is worse than asking again.
func TestSendDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	res, err := (&action.Dispatcher{URL: srv.URL}).Send(context.Background(), action.Request{ID: "a"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Accepted() || res.Status != http.StatusBadGateway {
		t.Fatalf("result = %+v", res)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want exactly one", calls.Load())
	}
}

func TestUnconfiguredDispatcherSendsNothing(t *testing.T) {
	var d *action.Dispatcher
	if d.Enabled() {
		t.Fatal("a nil dispatcher claims to be enabled")
	}
	if _, err := (&action.Dispatcher{}).Send(context.Background(), action.Request{}); err != action.ErrNotConfigured {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}
