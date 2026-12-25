package policy

import (
	"encoding/json"
	"errors"
	"testing"
)

const saved = `{"revision":7,"computer":{"computerId":"computer","generation":3,"name":"Mac","commands":"none","workspaces":[]},"step":{"configured":false,"reachable":"unknown","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false},"connector":{"generation":1,"profile":"farol","tunnelId":null,"tunnelClient":null,"credential":"missing","runtime":null,"challenge":null,"attachment":null,"lastVerifiedAttachment":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"unknown","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}`

// ask runs one command over the facts of one revision, both as they are read.
func ask(document, command string) (any, error) {
	var read facts
	if err := strict([]byte(document), &read); err != nil {
		return nil, err
	}
	var asked change
	if err := strict([]byte(command), &asked); err != nil {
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
		"duplicate key":   {saved, `{"kind":"rename","kind":"rename","now":"","input":{"name":"a"}}`},
		"two documents":   {saved, `{"kind":"rename","now":"","input":{"name":"a"}} {}`},
		"no input":        {saved, `{"kind":"rename","now":""}`},
		"connector input": {saved, `{"kind":"selectTunnel","now":"","input":{"tunnelId":1}}`},
	} {
		if answer, err := ask(c[0], c[1]); !errors.Is(err, errInput) {
			t.Error(name, answer, err)
		}
	}
}
