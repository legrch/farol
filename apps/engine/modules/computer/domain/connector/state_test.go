package connector

// The rules replay two tables of the desktop's answers:
// tests/fixtures/connector-record-cases.json (the record transforms, recorded
// while TypeScript still decided them) and connector-verdict-cases.json (the
// decisions, which a TypeScript test still generates). Each rule's test runs
// the rows of its operation.

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

const (
	recordTable = "../../../../../../tests/fixtures/connector-record-cases.json"
	recordNow   = "2026-12-23T10:00:00.000Z"
)

type recordRow struct {
	Name     string          `json:"name"`
	Op       string          `json:"op"`
	Settings Settings        `json:"settings"`
	Input    json.RawMessage `json:"input"`
	Answer   any             `json:"answer"`
	// Difference names why Go answers otherwise than the recorded desktop.
	Difference string `json:"difference,omitempty"`
}

// deliberate is Go's own answer for every place where it differs from the
// desktop on purpose. The row keeps the desktop's answer and the TypeScript
// test holds the same names: do not "repair" Go to agree with it.
var deliberate = map[string]any{}

// recordOperations names every operation of the table and so every rule that
// has rows. A new operation in TypeScript fails here until Go replays it.
var recordOperations = []string{
	"apply", "beginCredential", "completeCredential", "invalidate", "observeRuntime", "publishStop",
	"recordCredential", "releaseCredential", "selectApp", "selectClient", "selectTunnel",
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
			var refusal domain.ConnectorRefusal
			if errors.As(err, &refusal) {
				if !delta.Unchanged() {
					t.Errorf("a refusal carries a change")
				}
				answer = map[string]any{"refusal": string(refusal)}
			} else if err != nil {
				t.Fatalf("unclassified: %v", err)
			}
			want := row.Answer
			if row.Difference != "" {
				own, known := deliberate[row.Difference]
				if !known || reflect.DeepEqual(own, row.Answer) {
					t.Fatalf("%q is not a known difference from the desktop", row.Difference)
				}
				want = own
			}
			if got := generic(t, answer); !reflect.DeepEqual(got, want) {
				gotText, _ := json.Marshal(got)
				wantText, _ := json.Marshal(want)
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

const verdictTable = "../../../../../../tests/fixtures/connector-verdict-cases.json"

type verdictRow struct {
	Name   string          `json:"name"`
	Op     string          `json:"op"`
	Input  json.RawMessage `json:"input"`
	Answer any             `json:"answer"`
}

var verdictOperations = []string{
	"acknowledge", "admit", "attempt", "drain", "fault", "intent", "lostOpen",
	"order", "recovery", "refresh", "restartedApp", "resume", "transport",
}

func verdictRows(t *testing.T) []verdictRow {
	t.Helper()
	var rows []verdictRow
	loadRows(t, verdictTable, "farol.connector-verdict-cases/1", &rows)
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	return rows
}

// answers runs every row of one decision and holds it to the recorded answer.
func answers[I any](t *testing.T, op string, decide func(*testing.T, I) any) {
	t.Helper()
	ran := 0
	for _, row := range verdictRows(t) {
		if row.Op != op {
			continue
		}
		ran++
		t.Run(row.Name, func(t *testing.T) {
			var input I
			decodeExact(t, row.Input, &input)
			if got := generic(t, decide(t, input)); !reflect.DeepEqual(got, row.Answer) {
				gotText, _ := json.Marshal(got)
				wantText, _ := json.Marshal(row.Answer)
				t.Errorf("answer\n got %s\nwant %s", gotText, wantText)
			}
		})
	}
	if ran == 0 {
		t.Fatalf("no rows for %s", op)
	}
}

// refused is the answer of a rule that either refuses or admits.
func refused(t *testing.T, err error) any {
	t.Helper()
	if err == nil {
		return map[string]any{}
	}
	var refusal domain.ConnectorRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("unclassified: %v", err)
	}
	return map[string]any{"refusal": string(refusal)}
}

func TestEveryVerdictOperationIsReplayed(t *testing.T) {
	seen := []string{}
	for _, row := range verdictRows(t) {
		if !slices.Contains(seen, row.Op) {
			seen = append(seen, row.Op)
		}
	}
	slices.Sort(seen)
	if !slices.Equal(seen, verdictOperations) {
		t.Fatalf("operations %v", seen)
	}
}

func TestAnOutcomeSaysWhatWasWritten(t *testing.T) {
	for got, want := range map[Outcome]Outcome{
		Succeeded():    {Status: RecordDone},
		Declined("C"):  {Status: RecordRefused, Code: "C"},
		Uncertain("C"): {Status: RecordUnknown, Code: "C"},
		Recorded{
			Status: RecordDone,
			Code:   "K",
		}.Outcome(): {Status: RecordDone, Code: "K"},
	} {
		if got != want {
			t.Error(got, want)
		}
	}
}

// declaredRefusals reads the constants of ConnectorRefusal from the source of the errors, so a
// new code cannot be added without a row that records TypeScript's side of it.
func declaredRefusals(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../errors.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	ast.Inspect(file, func(node ast.Node) bool {
		value, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if kind, ok := value.Type.(*ast.Ident); !ok || kind.Name != "ConnectorRefusal" {
			return true
		}
		for _, expression := range value.Values {
			literal, ok := expression.(*ast.BasicLit)
			if !ok {
				t.Fatal("a refusal is not a literal")
			}
			code, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			codes = append(codes, code)
		}
		return true
	})
	slices.Sort(codes)
	return codes
}

func TestEveryRefusalHasARow(t *testing.T) {
	// Withheld access and the owner's Disconnect over a folder change are Go's
	// own: the desktop never decided over them.
	// The health check and the choice of a client moved here with their own tables.
	recorded := []string{string(domain.ErrConnectorWithheld), string(domain.ErrConnectorDisconnected),
		string(domain.ErrConnectorAppNotReady), string(domain.ErrConnectorExited), string(domain.ErrConnectorStop)}
	note := func(value any) {
		if object, ok := value.(map[string]any); ok {
			if code, ok := object["refusal"].(string); ok && !slices.Contains(recorded, code) {
				recorded = append(recorded, code)
			}
		}
	}
	for _, row := range recordRows(t) {
		var input any
		decodeExact(t, row.Input, &input)
		note(input)
		note(row.Answer)
	}
	for _, row := range verdictRows(t) {
		note(row.Answer)
	}
	slices.Sort(recorded)
	if declared := declaredRefusals(t); !slices.Equal(declared, recorded) {
		t.Fatalf("declared %v\nrecorded %v", declared, recorded)
	}
	if domain.ErrConnectorInput.Error() != "SETTINGS_INPUT_INVALID" {
		t.Fatal("a refusal reads as its code")
	}
}
