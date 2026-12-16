package connector

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

// Close refuses a malformed body, an unknown field and a missing operation
// ID before the session; it passes the decoded request and operation through
// and keeps the session's refusal.
func TestCloseValidatesTheWireBeforeTheSession(t *testing.T) {
	reason := "owner_stop"
	in := wire.ComputerConnectorClose{Binding: sessionBinding, Reason: &reason}
	body := sessionJSON(t, "ComputerConnectorClose", in)
	recovery := "none"
	closed := &wire.ComputerConnectorClosed{Binding: sessionBinding, Closed: true, Recovery: &recovery}
	var calls []string
	var refuse error
	method := Session{Close: func(_ context.Context, operation string, got wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
		if !reflect.DeepEqual(got, in) {
			t.Fatal("decoded request changed", got)
		}
		calls = append(calls, operation)
		if refuse != nil {
			return nil, refuse
		}
		return closed, nil
	}}.Methods()["computer.connector.close"]
	for name, request := range map[string]desktop.Request{
		"malformed body":       {OperationID: "close", Body: []byte("{")},
		"unknown field":        {OperationID: "close", Body: sessionUnknown(body)},
		"missing operation ID": {Body: body},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	out, err := method.Handle(context.Background(), desktop.Request{OperationID: "close", Body: body})
	want, _ := json.Marshal(closed)
	if err != nil || out.Status != "ok" || string(out.Data) != string(want) || len(calls) != 1 || calls[0] != "close" {
		t.Fatal("close", out, err, calls)
	}
	refuse = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	if out, err := method.Handle(context.Background(), desktop.Request{OperationID: "close", Body: body}); err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" {
		t.Fatal("refused close", out, err)
	}
}
