package session

import (
	"encoding/base64"
	"os"
	"slices"
	"testing"
)

// The rows were written by the desktop's TypeScript that answered them.
func TestProvenAnswersEveryFrozenHistory(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/history-facts.json")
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
		// A history names the checkpoint it carries, and no other.
		var named []string
		if row["carried"] != nil {
			envelope, _ := ValidateEnvelope(row["carried"], 256*1024)
			named = []string{envelope.CheckpointID}
		}
		if got := Checkpoints(history); !slices.Equal(got, named) {
			t.Errorf("%s: names %v, want %v", row["name"], got, named)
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

func TestCheckpointsAreNamedByTransportMarkersOnly(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"checkpointId":"checkpoint-1"}`))
	marker := "farol-checkpoint-v1:" + payload
	message := func(content any) []any { return []any{Object{{Name: "content", Value: content}}} }
	block := func(text string) Object {
		return Object{{Name: "type", Value: "input_text"}, {Name: "text", Value: text}}
	}
	for name, c := range map[string]struct {
		history []any
		named   bool
	}{
		"a compaction item": {history: []any{Object{{Name: "type", Value: "compaction"},
			{Name: "encrypted_content", Value: marker}}}, named: true},
		"a line of a message":       {history: message("Summary follows.\n" + marker), named: true},
		"the blocks of a message":   {history: message([]any{block(marker[:9]), block(marker[9:])}), named: true},
		"inside a line":             {history: message("the marker " + marker)},
		"another item's ciphertext": {history: []any{Object{{Name: "type", Value: "reasoning"}, {Name: "encrypted_content", Value: marker}}}},
		"padded base64":             {history: message(marker + "=")},
		"no identity":               {history: message("farol-checkpoint-v1:" + base64.RawURLEncoding.EncodeToString([]byte(`{}`)))},
		"no history":                {},
	} {
		var want []string
		if c.named {
			want = []string{"checkpoint-1"}
		}
		if got := Checkpoints(c.history); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
