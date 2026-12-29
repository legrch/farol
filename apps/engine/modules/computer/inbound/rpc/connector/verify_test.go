package connector

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Both verification methods refuse a malformed body, an unknown field and an
// operation ID before the session, bind the request to their own slot and
// disclose the session's state unchanged.
func TestVerifyValidatesTheWireBeforeTheSession(t *testing.T) {
	slot := slotHandle{name: "published"}
	disclosed := &wireVerificationState{Binding: sessionBinding}
	var got []session.VerifyCommand
	methods := served(t, sessionDouble{verify: func(_ context.Context, cmd session.VerifyCommand) (*session.VerifyResult, error) {
		got = append(got, cmd)
		return &session.VerifyResult{State: connectorwire.VerificationState{Binding: heldBinding}}, nil
	}}, slot)
	want, _ := json.Marshal(disclosed)
	for _, test := range []struct {
		method    string
		body      []byte
		catalogue bool
		workspace string
	}{
		{"computer.connector.verify", sessionJSON(t, "ComputerConnectorVerify", wire.ComputerConnectorVerify{Challenge: "challenge", WorkspaceId: "work", CallId: "call"}), false, "work"},
		{"computer.connector.catalogueverify", sessionJSON(t, "ComputerConnectorCatalogueVerify", wire.ComputerConnectorCatalogueVerify{Challenge: "challenge", CallId: "call"}), true, ""},
	} {
		got = nil
		method := methods[test.method]
		for name, request := range map[string]envelope.Request{
			"malformed body": {Body: []byte("{")},
			"unknown field":  {Body: sessionUnknown(test.body)},
			"operation ID":   {OperationID: "verify", Body: test.body},
		} {
			out, err := method.Handle(context.Background(), request)
			requireInvalid(t, test.method+" "+name, out, err)
		}
		out, err := method.Handle(context.Background(), envelope.Request{Body: test.body})
		if err != nil || out.Status != "ok" || string(out.Data) != string(want) {
			t.Fatal(test.method, out, err)
		}
		command := session.VerifyCommand{Slot: slot, Catalogue: test.catalogue, Challenge: "challenge", WorkspaceID: test.workspace, CallID: "call"}
		if len(got) != 1 || got[0] != command {
			t.Fatal(test.method, got)
		}
	}
}
