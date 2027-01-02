package audit

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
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
	var recorded struct {
		Interrupted []json.RawMessage
	}
	fixture(t, "desktop-rows.json", &recorded)
	want := compact(t, recorded.Interrupted[0])
	var row Entry
	if json.Unmarshal([]byte(want), &row) != nil {
		t.Fatal(want)
	}
	notice := Interrupted(row.ID, row.At)
	if got := string(fields.Marshal(notice)); got != want {
		t.Fatalf("\n%s\n%s", got, want)
	}
	other := "OPERATION_OUTCOME_UNKNOWN"
	if Noticed(nil) || Noticed([]Entry{{}, {Code: &other}}) || !Noticed([]Entry{{}, notice}) {
		t.Fatal("presence")
	}
}

// The identity of a notice is one the log's own reader takes, and the same for
// one command in every launch. An entry of another code never stands for it.
func TestANoticeIsKnownByItsCommand(t *testing.T) {
	first := NoticeID("first")
	if first != "0a0b32ed-23a2-8863-8f50-72a85d7b1dc2" || first == NoticeID("second") || !uuidPattern.MatchString(first) {
		t.Fatal(first)
	}
	commands := map[string]int64{
		"first":  10,
		"second": 20,
	}
	other := "OPERATION_OUTCOME_UNKNOWN"
	if got := Unnoticed([]Entry{{}, {
		ID:   first,
		At:   30,
		Code: &other,
	}}, commands, 40, 0); !slices.Equal(got, []string{NoticeID("second"), first}) {
		t.Fatal(got)
	}
	if got := Unnoticed([]Entry{Interrupted(first, 5)}, commands, 40, 0); !slices.Equal(got, []string{NoticeID("second")}) {
		t.Fatal(got)
	}
}
