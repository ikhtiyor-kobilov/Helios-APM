package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeDriver records what Apply asks of a backend without needing one.
type fakeDriver struct {
	applied   map[int]string
	executed  []string
	recorded  []Migration
	ensureErr error
	execErr   error
	failOn    string // statement substring that should fail
}

func newFakeDriver() *fakeDriver {
	return &fakeDriver{applied: map[int]string{}}
}

func (f *fakeDriver) EnsureVersionTable(context.Context) error { return f.ensureErr }

func (f *fakeDriver) AppliedVersions(context.Context) (map[int]string, error) {
	out := make(map[int]string, len(f.applied))
	for k, v := range f.applied {
		out[k] = v
	}
	return out, nil
}

func (f *fakeDriver) Exec(_ context.Context, stmt string) error {
	if f.execErr != nil {
		return f.execErr
	}
	if f.failOn != "" && strings.Contains(stmt, f.failOn) {
		return errors.New("statement failed: " + f.failOn)
	}
	f.executed = append(f.executed, stmt)
	return nil
}

func (f *fakeDriver) RecordApplied(_ context.Context, m Migration) error {
	f.applied[m.Version] = m.Checksum()
	f.recorded = append(f.recorded, m)
	return nil
}

func migrations() []Migration {
	return []Migration{
		{Version: 1, Name: "one", Statements: []string{"CREATE ONE", "INDEX ONE"}},
		{Version: 2, Name: "two", Statements: []string{"CREATE TWO"}},
	}
}

func TestApply_RunsEveryStatementInOrder(t *testing.T) {
	d := newFakeDriver()

	applied, err := Apply(context.Background(), d, migrations())
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	wantExec := []string{"CREATE ONE", "INDEX ONE", "CREATE TWO"}
	if len(d.executed) != len(wantExec) {
		t.Fatalf("executed %q, want %q", d.executed, wantExec)
	}
	for i := range wantExec {
		if d.executed[i] != wantExec[i] {
			t.Errorf("statement %d = %q, want %q", i, d.executed[i], wantExec[i])
		}
	}
	if len(applied) != 2 || applied[0] != 1 || applied[1] != 2 {
		t.Errorf("applied = %v, want [1 2]", applied)
	}
}

func TestApply_SkipsAlreadyAppliedMigrations(t *testing.T) {
	ms := migrations()
	d := newFakeDriver()
	d.applied[1] = ms[0].Checksum()

	applied, err := Apply(context.Background(), d, ms)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if len(applied) != 1 || applied[0] != 2 {
		t.Errorf("applied = %v, want [2]", applied)
	}
	for _, stmt := range d.executed {
		if strings.Contains(stmt, "ONE") {
			t.Errorf("re-executed an applied migration: %q", stmt)
		}
	}
}

func TestApply_IsIdempotent(t *testing.T) {
	d := newFakeDriver()
	if _, err := Apply(context.Background(), d, migrations()); err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	before := len(d.executed)

	applied, err := Apply(context.Background(), d, migrations())
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if len(applied) != 0 {
		t.Errorf("second run applied %v, want none", applied)
	}
	if len(d.executed) != before {
		t.Errorf("second run executed %d extra statements", len(d.executed)-before)
	}
}

func TestApply_DetectsEditedMigration(t *testing.T) {
	ms := migrations()
	d := newFakeDriver()
	d.applied[1] = "0000000000000000000000000000000000000000000000000000000000000000"

	_, err := Apply(context.Background(), d, ms)
	if err == nil {
		t.Fatal("Apply succeeded despite a checksum mismatch, want error")
	}
	if !strings.Contains(err.Error(), "checksum") {
		t.Errorf("error = %q, want it to mention the checksum", err)
	}
}

func TestApply_StopsAtFirstFailureAndDoesNotRecordIt(t *testing.T) {
	d := newFakeDriver()
	d.failOn = "INDEX ONE"

	applied, err := Apply(context.Background(), d, migrations())
	if err == nil {
		t.Fatal("Apply succeeded despite a failing statement, want error")
	}
	if len(applied) != 0 {
		t.Errorf("applied = %v, want none recorded before the failure", applied)
	}
	if _, ok := d.applied[1]; ok {
		t.Error("failed migration was recorded as applied")
	}
	for _, stmt := range d.executed {
		if stmt == "CREATE TWO" {
			t.Error("continued past a failed migration")
		}
	}
}

func TestApply_ReportsWhichMigrationFailed(t *testing.T) {
	d := newFakeDriver()
	d.failOn = "CREATE TWO"

	_, err := Apply(context.Background(), d, migrations())
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "002_two") {
		t.Errorf("error = %q, want it to name migration 002_two", err)
	}
}

func TestApply_PropagatesEnsureVersionTableFailure(t *testing.T) {
	d := newFakeDriver()
	d.ensureErr = errors.New("no permission")

	if _, err := Apply(context.Background(), d, migrations()); err == nil {
		t.Fatal("Apply succeeded despite EnsureVersionTable failing, want error")
	}
}

func TestApply_RejectsGapsAgainstAppliedHistory(t *testing.T) {
	// Version 2 is recorded but 1 is not: someone merged migrations out of
	// order. Applying 1 now would run it against a schema that already has 2.
	ms := migrations()
	d := newFakeDriver()
	d.applied[2] = ms[1].Checksum()

	_, err := Apply(context.Background(), d, ms)
	if err == nil {
		t.Fatal("Apply succeeded on an out-of-order migration, want error")
	}
	if !strings.Contains(err.Error(), "out of order") {
		t.Errorf("error = %q, want it to mention out of order", err)
	}
}
