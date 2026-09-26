package report_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
	"github.com/helios-io/helios/internal/report"
	"github.com/helios-io/helios/internal/synthetic"
)

var end = time.Date(2026, 9, 28, 9, 0, 0, 0, time.UTC) // a Monday

func red(calls, errors uint64, p95 time.Duration) model.RED {
	return model.RED{Calls: calls, Errors: errors, ErrorRate: model.ErrorRatio(errors, calls), Latency: model.Quantiles{P95: uint64(p95)}}
}

func sources() report.Sources {
	return report.Sources{
		Services: func(_ context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error) {
			if f.Range.To.Equal(end) {
				return []model.ServiceSummary{
					{Name: "checkout", RED: red(10000, 400, 300*time.Millisecond)},
					{Name: "search", RED: red(10000, 10, 90*time.Millisecond)},
				}, nil
			}
			return []model.ServiceSummary{
				{Name: "checkout", RED: red(10000, 20, 120*time.Millisecond)},
				{Name: "search", RED: red(10000, 10, 80*time.Millisecond)},
			}, nil
		},
		Incidents: func(context.Context, incident.Filter) ([]incident.Incident, error) {
			resolved := end.Add(-48*time.Hour + 30*time.Minute)
			return []incident.Incident{
				{ID: 1, Title: "checkout failing", Severity: incident.SeverityCritical, StartedAt: end.Add(-48 * time.Hour), ResolvedAt: &resolved},
				{ID: 2, Title: "search slow", Severity: incident.SeverityWarning, StartedAt: end.Add(-2 * time.Hour)},
				{ID: 3, Title: "last month", Severity: incident.SeverityCritical, StartedAt: end.Add(-30 * 24 * time.Hour)},
			}, nil
		},
		Synthetics: func(context.Context) ([]synthetic.Check, error) {
			return []synthetic.Check{
				{Name: "shop up", URL: "https://shop.example.com", Enabled: true, Last: &synthetic.Result{OK: false, Error: "got 503"}},
				{Name: "api up", URL: "https://api.example.com", Enabled: true, Last: &synthetic.Result{OK: true}},
			}, nil
		},
	}
}

func TestBuildSaysWhatGotWorseAndWhatBroke(t *testing.T) {
	r, err := report.Build(context.Background(), sources(), end)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(r.Worse) != 1 || r.Worse[0].Service != "checkout" {
		t.Fatalf("worse = %+v, want checkout only (search moved 10ms)", r.Worse)
	}
	if !strings.Contains(r.Worse[0].Why, "4.00%") || !strings.Contains(r.Worse[0].Why, "0.20%") || !strings.Contains(r.Worse[0].Why, "300ms") {
		t.Errorf("why = %q, want both numbers for both changes", r.Worse[0].Why)
	}
	inc := r.Incidents
	if inc.Opened != 2 || inc.Resolved != 1 || inc.StillOpen != 1 || inc.MTTRMinutes != 30 {
		t.Fatalf("incidents = %+v, want last month's left out and a 30 minute MTTR", inc)
	}
	if inc.Worst[0].ID != 1 {
		t.Errorf("the critical incident is not first: %+v", inc.Worst)
	}
	if len(r.Down) != 1 || r.Down[0].Name != "shop up" {
		t.Fatalf("down = %+v", r.Down)
	}

	text := r.Text()
	for _, want := range []string{"checkout — failing", "2 opened, 1 resolved, 1 still open", "resolved in 30 min on average", "shop up", "got 503"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text is missing %q:\n%s", want, text)
		}
	}
	if msg := r.Message("https://helios.example.com/"); msg.URL != "https://helios.example.com/report" || msg.Severity != "warning" {
		t.Errorf("message = %+v", msg)
	}
}

func TestBuildWithNothingToRead(t *testing.T) {
	r, err := report.Build(context.Background(), report.Sources{}, end)
	if err != nil || !strings.Contains(r.Text(), "nothing measurably") {
		t.Fatalf("empty report: %v\n%s", err, r.Text())
	}
}

func TestSchedule(t *testing.T) {
	s, err := report.ParseSchedule("monday 09:00", time.UTC)
	if err != nil {
		t.Fatalf("ParseSchedule: %v", err)
	}
	if got := s.Last(end); !got.Equal(end) {
		t.Errorf("at the slot itself: Last = %s", got)
	}
	if got := s.Last(end.Add(-time.Minute)); !got.Equal(end.AddDate(0, 0, -7)) {
		t.Errorf("a minute before: Last = %s, want the week before", got)
	}
	if got := s.Last(end.Add(50 * time.Hour)); !got.Equal(end) {
		t.Errorf("on Wednesday: Last = %s, want Monday", got)
	}
	for _, bad := range []string{"", "mon", "someday 09:00", "mon 9am"} {
		if _, err := report.ParseSchedule(bad, time.UTC); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

type channels []notify.Channel

func (c channels) Channels(context.Context) ([]notify.Channel, error) { return c, nil }

type dispatch struct{ sent []notify.Message }

func (d *dispatch) Dispatch(_ context.Context, chs []notify.Channel, m notify.Message, _, _ string) error {
	for range chs {
		d.sent = append(d.sent, m)
	}
	return nil
}

func TestSendGoesToTheNamedEnabledChannelsOnly(t *testing.T) {
	d := &dispatch{}
	sched, _ := report.ParseSchedule("mon 09:00", time.UTC)
	r := report.NewRunner(report.RunnerOptions{
		Sources: sources(), Schedule: sched, ChannelNames: []string{"Ops Mail", "gone"},
		Channels: channels{
			{Name: "ops mail", Enabled: true},
			{Name: "pager", Enabled: true},
			{Name: "gone", Enabled: false},
		},
		Dispatch: d, Now: func() time.Time { return end },
	})
	if err := r.Send(context.Background()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(d.sent) != 1 || !strings.Contains(d.sent[0].Body, "checkout") {
		t.Fatalf("sent = %+v, want one message to the enabled named channel", d.sent)
	}
}
