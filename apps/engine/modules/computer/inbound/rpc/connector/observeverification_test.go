package connector

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The observation refuses a malformed body, an unknown field and an
// operation ID before the session; it echoes only the check ID the session
// reports and keeps a refusal's code.
func TestVerificationObservationReportsTheSessionCheckID(t *testing.T) {
	check := "check"
	query := wire.ComputerConnectorVerificationQuery{Binding: sessionBinding, CheckId: &check}
	body := sessionJSON(t, "ComputerConnectorVerificationQuery", query)
	echo := "echoed"
	var refuse error
	var got []session.ObserveVerificationQuery
	method := served(t, sessionDouble{observe: func(_ context.Context, q session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error) {
		got = append(got, q)
		if refuse != nil {
			return nil, refuse
		}
		return &session.ObserveVerificationResult{State: connectorwire.VerificationState{Binding: heldBinding, CheckID: &echo}}, nil
	}}, nil)["computer.connector.verification"]
	for name, request := range map[string]envelope.Request{
		"malformed body": {Body: []byte("{")},
		"unknown field":  {Body: sessionUnknown(body)},
		"operation ID":   {OperationID: "observe", Body: body},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	out, err := method.Handle(context.Background(), envelope.Request{Body: body})
	want, _ := json.Marshal(wireVerificationState{Binding: sessionBinding, CheckId: &echo})
	if err != nil || out.Status != "ok" || string(out.Data) != string(want) {
		t.Fatal("observation", out, err)
	}
	if len(got) != 1 || got[0].Slot != nil || got[0].Binding != heldBinding || got[0].CheckID == nil || *got[0].CheckID != check {
		t.Fatal("observation query", got)
	}
	refuse = authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "computer-policy")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "unknown" || out.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
		t.Fatal("unconfirmed observation", out, err)
	}
}

// The host observation observes the current slot; a socket observation
// stays bound to the slot that published it.
func TestSessionVerificationObservationIsBoundToItsSlot(t *testing.T) {
	var got []session.SlotHandle
	a := sessionDouble{observe: func(_ context.Context, q session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error) {
		got = append(got, q.Slot)
		return &session.ObserveVerificationResult{State: connectorwire.VerificationState{Binding: heldBinding}}, nil
	}}
	slot := slotHandle{name: "published"}
	body := sessionJSON(t, "ComputerConnectorVerificationQuery", wire.ComputerConnectorVerificationQuery{Binding: sessionBinding})
	for _, method := range []envelope.Method{served(t, a, nil)["computer.connector.verification"], served(t, a, slot)["computer.connector.verification"]} {
		if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
	}
	if len(got) != 2 || got[0] != nil || got[1] != slot {
		t.Fatal("observation slots", got)
	}
}
