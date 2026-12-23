package connector

// The rules replay tests/fixtures/connector-record-cases.json, which
// tests/unit/connector-record-cases.test.ts generates from the desktop's
// current TypeScript owner. Each rule's test runs the rows of its operation.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
)

const (
	recordTable = "../../../../tests/fixtures/connector-record-cases.json"
	recordNow   = "2026-12-23T10:00:00.000Z"
)

type recordRow struct {
	Name     string          `json:"name"`
	Op       string          `json:"op"`
	Settings Settings        `json:"settings"`
	Input    json.RawMessage `json:"input"`
	Answer   any             `json:"answer"`
}

// recordOperations names every operation of the table and so every rule that
// has rows. A new operation in TypeScript fails here until Go replays it.
var recordOperations = []string{
	"apply", "attach", "beginCredential", "capture", "clearPending", "completeCredential",
	"invalidate", "observeRuntime", "prepareChallenge", "publishStop", "recordCredential",
	"recordPending", "releaseCredential", "retain", "selectApp", "selectClient", "selectTunnel",
}

// decodeExact refuses a field the Go values do not carry, so a new fact on the
// TypeScript side cannot be dropped silently.
func decodeExact(t *testing.T, data []byte, into any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
}

func loadRows(t *testing.T, path, schema string, into any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Schema string          `json:"schema"`
		Cases  json.RawMessage `json:"cases"`
	}
	decodeExact(t, data, &table)
	if table.Schema != schema {
		t.Fatalf("schema %q", table.Schema)
	}
	decodeExact(t, table.Cases, into)
}

func recordRows(t *testing.T) []recordRow {
	t.Helper()
	var rows []recordRow
	loadRows(t, recordTable, "farol.connector-record-cases/1", &rows)
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	return rows
}

func generic(t *testing.T, value any) any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// replay runs every row of one operation and holds the rule to the recorded
// answer and to leaving its input as it was.
func replay[I any](t *testing.T, op string, rule func(Settings, I) (Delta, error)) {
	t.Helper()
	ran := 0
	for _, row := range recordRows(t) {
		if row.Op != op {
			continue
		}
		ran++
		t.Run(row.Name, func(t *testing.T) {
			var input I
			decodeExact(t, row.Input, &input)
			before := generic(t, row.Settings)
			delta, err := rule(row.Settings, input)
			answer := map[string]any{"delta": delta}
			var refusal Refusal
			if errors.As(err, &refusal) {
				if !delta.Unchanged() {
					t.Errorf("a refusal carries a change")
				}
				answer = map[string]any{"refusal": string(refusal)}
			} else if err != nil {
				t.Fatalf("unclassified: %v", err)
			}
			if got := generic(t, answer); !reflect.DeepEqual(got, row.Answer) {
				gotText, _ := json.Marshal(got)
				wantText, _ := json.Marshal(row.Answer)
				t.Errorf("answer\n got %s\nwant %s", gotText, wantText)
			}
			if !reflect.DeepEqual(generic(t, row.Settings), before) {
				t.Errorf("the rule changed its input")
			}
		})
	}
	if ran == 0 {
		t.Fatalf("no rows for %s", op)
	}
}

type none struct{}

func TestEveryRecordOperationIsReplayed(t *testing.T) {
	seen := []string{}
	for _, row := range recordRows(t) {
		if !slices.Contains(seen, row.Op) {
			seen = append(seen, row.Op)
		}
	}
	slices.Sort(seen)
	if !slices.Equal(seen, recordOperations) {
		t.Fatalf("operations %v", seen)
	}
}
