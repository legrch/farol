package audit

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestRetentionMatchesTheFrozenRows(t *testing.T) {
	raw, err := os.ReadFile("testdata/retention.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows struct {
		Now   int64
		Cases []struct {
			Segments []struct {
				Name  string
				Size  int64
				Index json.RawMessage
			}
			Order   []string
			Deleted []string
		}
		Settle []string
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows.Cases) == 0 {
		t.Fatal(err)
	}
	for n, c := range rows.Cases {
		var segments []Retained
		for _, s := range c.Segments {
			var index Index
			if err := json.Unmarshal(s.Index, &index); err != nil {
				t.Fatal(err)
			}
			segments = append(segments, Retained{
				Name:  s.Name,
				Bytes: s.Size + int64(len(fields.Marshal(s.Index))),
				Index: index,
			})
		}
		Order(segments)
		var order []string
		for _, s := range segments {
			order = append(order, s.Name)
		}
		if doomed := Doomed(segments, rows.Now, Kept); !slices.Equal(order, c.Order) || !slices.Equal(doomed, c.Deleted) {
			t.Errorf("case %d: order %v deleted %v", n, order, doomed)
		}
	}
	var settled []string
	for _, entry := range Settle([]Entry{{ID: "0", At: 3}, {ID: "1", At: 1}, {ID: "2", At: 2}, {ID: "3", At: 1}}, 3) {
		settled = append(settled, entry.ID)
	}
	if !slices.Equal(settled, rows.Settle) {
		t.Errorf("settled %v", settled)
	}
}

func TestOnlyTheLogsOwnFileNamesAreRead(t *testing.T) {
	name := "1234567890123-00000000-0000-4000-8000-000000000001"
	if !Segment(name+".jsonl") || Segment(name+".jsonl.index.json") || Segment("123-x.jsonl") || !DiagnosticsFile(name+".diagnostics.json") ||
		DiagnosticsFile(name+".jsonl") || !Writer(name) || Writer("../"+name) {
		t.Fatal("names")
	}
}

func TestADiagnosticsFileGoesPastItsBudgetOrTheWindow(t *testing.T) {
	now := int64(1_790_000_000_000)
	day := Day.Milliseconds()
	recent, old := "1789913600000-x", "1787000000000-x"
	if Expired(recent, 65536, now, Kept) || !Expired(recent, 65537, now, Kept) || !Expired(old, 1, now+day, Kept) || !Stale(old, now, Kept) || Stale(recent, now, Kept) {
		t.Fatal("expiry")
	}
}
