package container

import (
	"context"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Actual registered wire handlers and Go owners; the endpoint, filesystem and
// journal are injected. This is not native/socket/normal-app acceptance.
func connectorMutationInvoke(t *testing.T, s *computerConnector, method, operation string, in any) *desktop.Outcome {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	handler := connectorEndpointOf(t, s).methods[method]
	if handler.Handle == nil {
		t.Fatal("missing registered mutation route", method)
	}
	out, err := handler.Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: operation, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func connectorWireWrite(t *testing.T, s *computerConnector) wire.ComputerConnectorWrite {
	t.Helper()
	return wire.ComputerConnectorWrite{Execution: connectorEndpointOf(t, s).current(t).Execution, CallId: "write-call", WorkspaceId: "work", RelativePath: "note.md", Content: "new"}
}

func connectorWireResult(t *testing.T, out *desktop.Outcome) wire.ComputerConnectorMutationResponse {
	t.Helper()
	var result wire.ComputerConnectorMutationResponse
	if out == nil || out.Status != "ok" || wire.Validate("ComputerConnectorMutationResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil {
		t.Fatal("invalid mutation reply", out)
	}
	return result
}
