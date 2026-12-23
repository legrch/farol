package policy

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

const saved = `{"revision":7,"computer":{"computerId":"computer","generation":3,"name":"Mac","commands":"none","workspaces":[]},"step":{"configured":false,"reachable":"unknown","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false},"connector":{"generation":1,"profile":"farol","tunnelId":null,"tunnelClient":null,"credential":"missing","runtime":null,"challenge":null,"attachment":null,"lastVerifiedAttachment":null},"connect":{"visited":false,"skipped":false,"configured":false,"reachable":"unknown","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}`

func ask(t *testing.T, facts, command string) *desktop.Outcome {
	t.Helper()
	body, err := json.Marshal(wire.ComputerSettingsPolicyRequest{Revision: "7", Facts: facts, Command: command})
	if err != nil {
		t.Fatal(err)
	}
	out, err := Methods()["computer.settings.policy"].Handle(context.Background(), desktop.Request{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnAnswerNamesTheRevisionItWasComputedFrom(t *testing.T) {
	out := ask(t, saved, `{"kind":"rename","now":"","input":{"name":"Studio"}}`)
	var response wire.ComputerSettingsPolicyResponse
	if out.Status != "ok" || json.Unmarshal(out.Data, &response) != nil || response.Revision != "7" {
		t.Fatal(out)
	}
	var patch map[string]any
	if err := json.Unmarshal([]byte(response.Patch), &patch); err != nil {
		t.Fatal(err)
	}
	if patch["revision"] != 8.0 || patch["name"] != "Studio" || patch["generation"] != 4.0 {
		t.Fatal(patch)
	}
	out = ask(t, saved, `{"kind":"commands","now":"","input":{"commands":"none"}}`)
	if json.Unmarshal(out.Data, &response) != nil || !reflect.DeepEqual(response.Patch, "{}") {
		t.Fatal("an unchanged choice has a patch", response.Patch)
	}
}

func TestARuleRefusesWithItsCode(t *testing.T) {
	for command, code := range map[string]string{
		`{"kind":"remove","now":"","input":{"workspaceId":"absent"}}`:                 "WORKSPACE_NOT_FOUND",
		`{"kind":"releaseCredential","now":"","input":{"generation":1,"revision":7}}`: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
	} {
		if out := ask(t, saved, command); out.Status != "refused" || out.Code != code || out.Data != nil {
			t.Error(command, out)
		}
	}
}

func TestADocumentOutsideTheClosedShapeReachesNoRule(t *testing.T) {
	for name, c := range map[string][2]string{
		"another revision": {strings.Replace(saved, `"revision":7`, `"revision":8`, 1), `{"kind":"load","now":"","input":{}}`},
		"unknown kind":     {saved, `{"kind":"confirm","now":"","input":{}}`},
		"unknown input":    {saved, `{"kind":"rename","now":"","input":{"name":"a","more":1}}`},
		"unknown fact":     {`{"revision":7,"more":true}`, `{"kind":"load","now":"","input":{}}`},
		"duplicate key":    {saved, `{"kind":"load","kind":"load","now":"","input":{}}`},
		"two documents":    {saved, `{"kind":"load","now":"","input":{}} {}`},
		"no input":         {saved, `{"kind":"load","now":""}`},
		"connector input":  {saved, `{"kind":"selectTunnel","now":"","input":{"tunnelId":1}}`},
	} {
		if out := ask(t, c[0], c[1]); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Error(name, out)
		}
	}
}
