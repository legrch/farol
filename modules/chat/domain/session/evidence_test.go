package session

import (
	"os"
	"testing"
)

// The rows were written by the desktop's TypeScript that answered them.
func TestProvenAnswersEveryFrozenHistory(t *testing.T) {
	raw, err := os.ReadFile("../../../../tests/fixtures/history-facts.json")
	if err != nil {
		t.Fatal(err)
	}
	value, ok := Parse(raw)
	rows, isList := value.([]any)
	if !ok || !isList || len(rows) == 0 {
		t.Fatal("no rows")
	}
	for _, value := range rows {
		row, ok := Fields(value, "name", "history", "carried", "facts")
		if !ok {
			t.Fatal("a row is not a row")
		}
		var carried *Content
		if row["carried"] != nil {
			envelope, err := ValidateEnvelope(row["carried"], 256*1024)
			if err != nil {
				t.Fatal(row["name"], err)
			}
			carried = &envelope.Content
		}
		history, ok := row["history"].([]any)
		if !ok {
			t.Fatal("no history", row["name"])
		}
		facts := Proven(history, carried)
		got := Encode(Object{
			{"receipts", list(facts.Receipts, plain)},
			{"carriedWork", list(facts.CarriedWork, Evidence.value)},
			{"unresolved", list(facts.Unresolved, Unresolved.value)},
		})
		if want := Encode(row["facts"]); string(got) != string(want) {
			t.Errorf("%s:\n got %s\nwant %s", row["name"], got, want)
		}
	}
}
