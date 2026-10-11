package model

import "testing"

func TestNewDatabaseStatements_KeepsEveryStatementAndMarksTheOnesThatMoved(t *testing.T) {
	shifts := []StatementShift{
		{Service: "checkout", Dependency: "orders-db", Statement: "SELECT * FROM orders WHERE id = ?", Calls: 4000, Traces: 100, Errors: 40},
		{Service: "checkout", Dependency: "orders-db", Statement: "INSERT INTO audit VALUES (?)", Calls: 100, Traces: 100},
	}
	findings := []StatementFinding{{
		StatementShift: shifts[0], Verdicts: []StatementVerdict{StatementAmplified}, CallsRatio: 20, Summary: "forty per request",
	}}

	rows := NewDatabaseStatements(shifts, findings)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want both statements", len(rows))
	}
	if rows[0].CallsPerRequest != 40 || rows[0].ErrorRate != 0.01 {
		t.Errorf("first = %+v", rows[0])
	}
	if len(rows[0].Verdicts) != 1 || rows[0].Verdicts[0] != StatementAmplified || rows[0].CallsRatio != 20 {
		t.Errorf("the finding was not attached: %+v", rows[0])
	}
	if len(rows[1].Verdicts) != 0 {
		t.Errorf("a statement that did not move carries verdicts: %+v", rows[1])
	}
}
