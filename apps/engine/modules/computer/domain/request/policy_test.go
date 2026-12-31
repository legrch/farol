package request

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const saved = `{"revision":7,"computer":{"computerId":"computer","generation":3,"name":"Mac","commands":"none","workspaces":[]},"step":{"configured":false,"reachable":"unknown","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false},"connector":{"generation":1,"profile":"farol","tunnelId":null,"tunnelClient":null,"credential":"missing","runtime":null,"confirmed":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"unknown","needsAction":null,"unavailable":null,"outcomeUnknown":false}}`

// ask runs one command over the facts of one revision, both as they are read.
func ask(documentText, command string) (any, error) {
	var read facts
	if err := strict([]byte(documentText), &read); err != nil {
		return nil, err
	}
	var asked change
	if err := json.Unmarshal([]byte(command), &asked); err != nil {
		return nil, err
	}
	return run(read, asked)
}

func TestARuleAnswersTheFieldsThatChange(t *testing.T) {
	answer, err := ask(saved, `{"kind":"rename","now":"","input":{"name":"Studio"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var patch map[string]any
	if err := json.Unmarshal(text(t, answer), &patch); err != nil {
		t.Fatal(err)
	}
	if patch["revision"] != 8.0 || patch["name"] != "Studio" || patch["generation"] != 4.0 {
		t.Fatal(patch)
	}
	answer, err = ask(saved, `{"kind":"commands","now":"","input":{"commands":"none"}}`)
	if err != nil || string(text(t, answer)) != "{}" {
		t.Fatal("an unchanged choice has a patch", answer, err)
	}
}

func TestARuleRefusesWithItsCode(t *testing.T) {
	for command, code := range map[string]string{
		`{"kind":"remove","now":"","input":{"workspaceId":"absent"}}`:                 "WORKSPACE_NOT_FOUND",
		`{"kind":"releaseCredential","now":"","input":{"generation":1,"revision":7}}`: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
	} {
		if answer, err := ask(saved, command); err == nil || err.Error() != code {
			t.Error(command, answer, err)
		}
	}
}

func TestADocumentOutsideTheClosedShapeReachesNoRule(t *testing.T) {
	for name, c := range map[string][2]string{
		"no kind: load":   {saved, `{"kind":"load","now":"","input":{}}`},
		"no kind: apply":  {saved, `{"kind":"apply","now":"","input":{"next":{},"provenPending":true}}`},
		"no kind: retain": {saved, `{"kind":"retain","now":"","input":{"after":{}}}`},
		"unknown kind":    {saved, `{"kind":"confirm","now":"","input":{}}`},
		"unknown input":   {saved, `{"kind":"rename","now":"","input":{"name":"a","more":1}}`},
		"unknown fact":    {`{"revision":7,"more":true}`, `{"kind":"rename","now":"","input":{"name":"a"}}`},
		"no input":        {saved, `{"kind":"rename","now":""}`},
		"connector input": {saved, `{"kind":"selectTunnel","now":"","input":{"tunnelId":1}}`},
	} {
		if answer, err := ask(c[0], c[1]); !errors.Is(err, domain.ErrPolicyInput) {
			t.Error(name, answer, err)
		}
	}
}

func TestChangeAppliesARuleToTheDocument(t *testing.T) {
	before, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	rename, err := Decide("rename", "", object(t, `{"name":"Desk"}`))
	if err != nil {
		t.Fatal(err)
	}
	after, err := rename(before)
	if err != nil || after.Text("computer.name") != "Desk" || after.Count("revision") != 2 || before.Text("computer.name") != "This Mac" {
		t.Fatalf("%v %s", err, document.Compact(after))
	}
	same, _ := Decide("commands", "", object(t, `{"commands":"none"}`))
	if got, err := same(before); err != nil || got != before {
		t.Fatalf("an unchanged choice must answer the given document: %v", err)
	}
}

// A change that no rule can decide is refused as it is read, before any document
// is asked for.
func TestAChangeOutsideTheSetIsNotRead(t *testing.T) {
	for name, c := range map[string]struct {
		kind  string
		input *document.Object
	}{
		"no kind":           {"", object(t, `{}`)},
		"unknown kind":      {"confirm", object(t, `{}`)},
		"no input":          {"rename", nil},
		"half of a pair":    {"rename", object(t, `{"name":"a\\\ud83d"}`)},
		"half in an object": {"rename", object(t, `{"name":{"\udc00":1}}`)},
	} {
		if read, err := Decide(c.kind, "", c.input); read != nil || !errors.Is(err, domain.ErrPolicyInput) {
			t.Error(name, err)
		}
	}
	for _, name := range []string{`\\ud83d`, `\ud83d\ude00`} {
		if _, err := Decide("rename", "", object(t, `{"name":"`+name+`"}`)); err != nil {
			t.Error(name, err)
		}
	}
}

// Nothing is decided over a document with text that the rules cannot carry: the
// answer would save another text in its place.
func TestADocumentWithHalfOfAPairReachesNoRule(t *testing.T) {
	before, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	change, err := Decide("commands", "", object(t, `{"commands":"workspace"}`))
	if err != nil {
		t.Fatal(err)
	}
	if next, err := change(before.With("computer.name", object(t, `{"a":"\ud83d"}`).Get("a"))); next != nil || !errors.Is(err, domain.ErrPolicyInput) {
		t.Fatal(next, err)
	}
}

func object(t *testing.T, raw string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	read, _ := value.(*document.Object)
	return read
}
