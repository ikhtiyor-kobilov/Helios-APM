package postgres

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestBinder_NumbersPlaceholdersInTheOrderArgumentsWereGiven(t *testing.T) {
	// PostgreSQL binds by position, so a clause built without its argument, or
	// out of order, is a query that runs and returns the wrong rows.
	b := &binder{}
	b.add("occurred_at >= ?", time.Now())
	b.add("service_name = ANY(?)", []string{"payment"})
	limit := b.next(50)

	where := b.where()
	for i, want := range []string{"$1", "$2"} {
		if !strings.Contains(where, want) {
			t.Errorf("clause %d is missing %s\n%s", i, want, where)
		}
	}
	if limit != "$3" {
		t.Errorf("limit placeholder = %s, want $3", limit)
	}
	if len(b.args) != 3 {
		t.Errorf("bound %d arguments, want 3", len(b.args))
	}
}

func TestBinder_WithoutClausesEmitsNoWhere(t *testing.T) {
	b := &binder{}
	if got := b.where(); got != "" {
		t.Errorf("where = %q, want empty", got)
	}
}

func TestUnmarshalMap(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want map[string]string
	}{
		{"empty column", "", nil},
		{"empty object", "{}", nil},
		{"strings", `{"pr":"https://example/1"}`, map[string]string{"pr": "https://example/1"}},
		// A CI webhook will eventually post a build number as a number.
		{"a number", `{"build":42}`, map[string]string{"build": "42"}},
		{"null", `{"rollback":null}`, map[string]string{"rollback": ""}},
		{"nested", `{"job":{"id":7}}`, map[string]string{"job": `{"id":7}`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := unmarshalMap([]byte(c.in))
			if err != nil {
				t.Fatalf("unmarshalMap(%q): %v", c.in, err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("key %q = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestUnmarshalMap_RejectsWhatIsNotAnObject(t *testing.T) {
	if _, err := unmarshalMap([]byte(`"a string"`)); err == nil {
		t.Error("a scalar was accepted as a metadata object")
	}
}

func TestMarshalMap_EmptyBecomesAnEmptyObject(t *testing.T) {
	// The column is NOT NULL with a '{}' default; writing SQL NULL into it
	// would fail on a constraint that has nothing to do with the caller.
	got, err := marshalMap(nil)
	if err != nil {
		t.Fatalf("marshalMap: %v", err)
	}
	if string(got) != "{}" {
		t.Errorf("marshalMap(nil) = %s, want {}", got)
	}
}

// stubRow replays one database row without a database.
type stubRow struct {
	values []any
	err    error
}

func (s stubRow) Scan(dest ...any) error {
	if s.err != nil {
		return s.err
	}
	for i, d := range dest {
		if i >= len(s.values) {
			break
		}
		switch target := d.(type) {
		case *int64:
			*target = s.values[i].(int64)
		case *string:
			*target = s.values[i].(string)
		case *[]byte:
			*target = s.values[i].([]byte)
		case *time.Time:
			*target = s.values[i].(time.Time)
		}
	}
	return nil
}

func TestScanChange_NormalisesTimeAndJSON(t *testing.T) {
	occurred := time.Date(2026, 9, 2, 14, 21, 47, 0, time.FixedZone("CEST", 2*60*60))
	created := occurred.Add(time.Second)

	event, err := scanChange(stubRow{values: []any{
		int64(7), model.ChangeDeploy, "payment", "production", "v2.4.1", "v2.4.0",
		"Payment service release", "", "ci", "github", "abc123",
		[]byte(`{"pr":"https://example/1"}`), []byte(`{}`), occurred, created,
	}})
	if err != nil {
		t.Fatalf("scanChange: %v", err)
	}

	if event.OccurredAt.Location() != time.UTC || event.CreatedAt.Location() != time.UTC {
		t.Errorf("times are not UTC: %s, %s", event.OccurredAt, event.CreatedAt)
	}
	if !event.OccurredAt.Equal(occurred) {
		t.Errorf("occurred_at = %s, want the same instant as %s", event.OccurredAt, occurred)
	}
	if event.Links["pr"] != "https://example/1" {
		t.Errorf("links = %v", event.Links)
	}
	if event.Metadata != nil {
		t.Errorf("metadata = %v, want nil for an empty object", event.Metadata)
	}
	if got := event.Label(); got != "payment@v2.4.1" {
		t.Errorf("Label = %q, want payment@v2.4.1", got)
	}
}

func TestChangeStore_InsertRejectsWhatTheSchemaWouldReject(t *testing.T) {
	// These are checked before the round trip so a webhook gets a clear 400
	// rather than a constraint violation from three layers down.
	store := NewChangeStore(&Client{})

	if _, err := store.Insert(t.Context(), model.ChangeEvent{OccurredAt: time.Now()}); err == nil {
		t.Error("a change event without a service was accepted")
	}
	if _, err := store.Insert(t.Context(), model.ChangeEvent{Service: "payment"}); err == nil {
		t.Error("a change event without a time was accepted")
	}
}

func TestChangeServiceClause(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter model.ChangeFilter
		want   string
		absent string
	}{
		{"named services", model.ChangeFilter{Services: []string{"cart"}}, "service_name = ANY($1)", "service_name = ''"},
		{"an application keeps the service-less", model.ChangeFilter{Services: []string{"cart"}, KeepServiceless: true},
			"(service_name = ANY($1) OR service_name = '')", ""},
		// An application none of whose services the caller may see still has
		// the changes that apply to everything, and nothing else.
		{"an empty application is not the whole log", model.ChangeFilter{Services: []string{}, KeepServiceless: true},
			"service_name = ''", "ANY"},
		{"no services is no clause", model.ChangeFilter{}, "", "service_name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &binder{}
			addChangeServices(b, tc.filter)
			where := b.where()
			if tc.want != "" && !strings.Contains(where, tc.want) {
				t.Errorf("where = %q, want %q", where, tc.want)
			}
			if tc.absent != "" && strings.Contains(where, tc.absent) {
				t.Errorf("where = %q, must not contain %q", where, tc.absent)
			}
		})
	}
}
