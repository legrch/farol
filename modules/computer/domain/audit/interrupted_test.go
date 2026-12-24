package audit

import (
	"bytes"
	"encoding/json"
	"testing"
)

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestTheNoticeOfAnInterruptedCommandIsTheDesktopsRow(t *testing.T) {
	var recorded struct{ Interrupted []json.RawMessage }
	fixture(t, "desktop-rows.json", &recorded)
	want := compact(t, recorded.Interrupted[0])
	var row Entry
	if json.Unmarshal([]byte(want), &row) != nil {
		t.Fatal(want)
	}
	notice := Interrupted(row.ID, row.At)
	if got := string(Marshal(notice)); got != want {
		t.Fatalf("\n%s\n%s", got, want)
	}
	other := "OPERATION_OUTCOME_UNKNOWN"
	if Noticed(nil, 0) || Noticed([]Entry{{}, {Code: &other}}, 0) || !Noticed([]Entry{{}, notice}, 0) {
		t.Fatal("presence")
	}
	if !Noticed([]Entry{notice}, notice.At) || Noticed([]Entry{notice, {Code: &other, At: notice.At + 1}}, notice.At+1) {
		t.Fatal("order")
	}
}
