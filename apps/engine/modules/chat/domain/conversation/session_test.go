package conversation

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

type savedRow struct {
	Available bool
	Record    string // "none", "retained" or "unresolved"
}

type policyTable struct {
	Addresses []struct {
		URL       string
		Origin    *string
		Canonical bool
	}
	Sessions []struct {
		savedRow
		Busy       bool
		State      View
		Continuity View
		Refusal    *Refusal
	}
	Retentions []struct {
		savedRow
		Outcome Outcome
		Routed  bool
		Fails   bool
		Address *string
		Answer  View
		Writes  []string
		After   savedRow
	}
	Recoveries []struct {
		Loaded      string // "failed" or a record
		Address     *string
		Origin      *string
		After       savedRow
		RetainedURL *string `json:"retainedUrl"`
	}
}

// policyRows reads what the TypeScript owners answered. An unknown field fails:
// a new kind of row must be replayed here.
func policyRows(t *testing.T) policyTable {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/retained-conversation-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	var table policyTable
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&table); err != nil {
		t.Fatal(err)
	}
	return table
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func memory(row savedRow, address string) Saved {
	held := Saved{Available: row.Available}
	switch row.Record {
	case "retained":
		held.Record = &Record{
			State:   RecordRetained,
			Address: address,
		}
	case "unresolved":
		held.Record = &Record{State: RecordUnresolved}
	}
	return held
}

func shape(held Saved) savedRow {
	row := savedRow{
		Available: held.Available,
		Record:    "none",
	}
	if held.Record != nil {
		row.Record = string(held.Record.State)
	}
	return row
}

func TestSavedViewGoldenRows(t *testing.T) {
	var views []View
	var refusals []Refusal
	for _, row := range policyRows(t).Sessions {
		held := memory(row.savedRow, saved)
		var want Refusal
		if row.Refusal != nil {
			want = *row.Refusal
		}
		got := held.Refusal(row.Busy)
		if held.State() != row.State || held.Continuity() != row.Continuity || got != want {
			t.Errorf("%+v: %q %q %q", row, held.State(), held.Continuity(), got)
		}
		views, refusals = append(views, held.State(), held.Continuity()), append(refusals, got)
	}
	// Every answer this package can give is one the rows have seen.
	for _, view := range []View{ViewNew, ViewNotObserved, ViewRetained, ViewReview, ViewUnavailable} {
		if !slices.Contains(views, view) {
			t.Error("no row answers", view)
		}
	}
	for _, refusal := range []Refusal{Admitted, TaskInProgress, StateFailed, ReviewRequired} {
		if !slices.Contains(refusals, refusal) {
			t.Error("no row refuses with", refusal)
		}
	}
}

func TestSavedRetentionGoldenRows(t *testing.T) {
	var outcomes []Outcome
	for _, row := range policyRows(t).Retentions {
		held := memory(row.savedRow, saved)
		step := held.Retention(row.Outcome, row.Routed, row.Address)
		answer, writes := step.Answer, []string{}
		if step.Write {
			after := "unresolved"
			if step.Address == nil {
				writes = append(writes, "unresolved")
			} else {
				after = "retained"
				writes = append(writes, "retain "+*step.Address)
			}
			// The caller's part: keep what was saved, or forget everything.
			if row.Fails {
				held, answer = Saved{}, ViewUnavailable
			} else {
				held = memory(savedRow{true, after}, saved)
			}
		}
		if answer != row.Answer || !slices.Equal(writes, row.Writes) || shape(held) != row.After {
			t.Errorf("%+v %s routed=%v address=%q fails=%v: %q %v %+v", row.savedRow, row.Outcome, row.Routed, text(row.Address), row.Fails, answer, writes, shape(held))
		}
		outcomes = append(outcomes, row.Outcome)
	}
	for _, outcome := range []Outcome{Completed, NotAuthenticated, FailedBeforeSubmit, OutcomeUnknown} {
		if !slices.Contains(outcomes, outcome) {
			t.Error("no row ends in", outcome)
		}
	}
}

func TestRecoverGoldenRows(t *testing.T) {
	rows := policyRows(t).Recoveries
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows {
		// A record that could not be read leaves the zero Saved.
		var held Saved
		if row.Loaded != "failed" {
			record := memory(savedRow{Record: row.Loaded}, text(row.Address)).Record
			held = Recover(record, text(row.Origin))
		}
		if shape(held) != row.After || held.Address() != text(row.RetainedURL) {
			t.Errorf("%s %q %q: %+v %q", row.Loaded, text(row.Address), text(row.Origin), shape(held), held.Address())
		}
	}
}

// A save that failed is not tried again in this run: the zero Saved writes
// nothing, admits nothing and opens nothing.
func TestSavedAfterAFailure(t *testing.T) {
	address := saved
	var lost Saved
	for _, outcome := range []Outcome{Completed, OutcomeUnknown} {
		if step := lost.Retention(outcome, true, &address); step.Write || step.Answer != ViewUnavailable {
			t.Errorf("%s: %+v", outcome, step)
		}
	}
	if lost.Refusal(false) != StateFailed || lost.Address() != "" {
		t.Error(lost.Refusal(false), lost.Address())
	}
}
