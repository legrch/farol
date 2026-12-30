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
// operation ID before the session and keeps a refusal's code.
func TestVerificationObservationAnswersTheSessionsBinding(t *testing.T) {
	body := sessionJSON(t, "ComputerConnectorVerificationQuery", wire.ComputerConnectorVerificationQuery{Binding: sessionBinding})
	var refuse error
	var got []session.ObserveVerificationQuery
	method := served(t, sessionDouble{observe: func(_ context.Context, q session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error) {
		got = append(got, q)
		if refuse != nil {
			return nil, refuse
		}
		return &session.ObserveVerificationResult{State: connectorwire.VerificationState{Binding: heldBinding}}, nil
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
	want, _ := json.Marshal(wireVerificationState{Binding: sessionBinding})
	if err != nil || out.Status != "ok" || string(out.Data) != string(want) {
		t.Fatal("observation", out, err)
	}
	if len(got) != 1 || got[0].Slot != nil || got[0].Binding != heldBinding {
		t.Fatal("observation query", got)
	}
	refuse = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" {
		t.Fatal("refused observation", out, err)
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
