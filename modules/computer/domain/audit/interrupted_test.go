package audit

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// desktopRows are the rows the desktop's recorder built, recorded before the
// rules moved here.
type desktopRows struct {
	Interrupted []json.RawMessage
	Executions  []struct{ Started, Observed json.RawMessage }
}

func recordedRows(t *testing.T) desktopRows {
	t.Helper()
	raw, err := os.ReadFile("testdata/desktop-rows.json")
	var rows desktopRows
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows.Interrupted) != 1 || len(rows.Executions) != 10 {
		t.Fatal(err, len(rows.Interrupted), len(rows.Executions))
	}
	return rows
}

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestTheNoticeOfAnInterruptedCommandIsTheDesktopsRow(t *testing.T) {
	want := compact(t, recordedRows(t).Interrupted[0])
	var row Entry
	if json.Unmarshal([]byte(want), &row) != nil {
		t.Fatal(want)
	}
	notice := Interrupted(row.ID, row.At)
	if got := string(Marshal(notice)); got != want {
		t.Fatalf("\n%s\n%s", got, want)
	}
	other := "OPERATION_OUTCOME_UNKNOWN"
	if Noticed(nil) || Noticed([]Entry{{}, {Code: &other}}) || !Noticed([]Entry{{}, notice}) {
		t.Fatal("presence")
	}
}
