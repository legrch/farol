//go:build darwin || linux

package computerroot_test

import (
	"encoding/json"
	"net"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// nativeMutationPeer is one open connector socket as its client speaks to it.
type nativeMutationPeer struct {
	stream net.Conn
	opened wire.ComputerConnectorOpened
	next   int
}

func writeNativeMutationJSON(t *testing.T, stream net.Conn, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := ipc.WriteFrame(stream, raw); err != nil {
		t.Fatal(err)
	}
}

func (p *nativeMutationPeer) call(t *testing.T, method, operation string, body any) *wire.Outcome {
	t.Helper()
	p.next++
	id := wireTestID(p.next)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	bound := wire.Context{
		ProfileId:         p.opened.Endpoint.Binding.ProfileId,
		BackendGeneration: p.opened.Endpoint.Binding.BackendGeneration,
	}
	params := wire.Call{
		Context: &bound,
		Body:    raw,
	}
	if operation != "" {
		params.OperationId = &operation
	}
	writeNativeMutationJSON(t, p.stream, wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params:  params,
	})
	raw, err = ipc.ReadFrame(p.stream)
	var reply wire.Response
	if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &reply) != nil || reply.Result == nil || reply.Result.RequestId != id || reply.Result.Context != bound || (reply.Result.OperationId == nil) != (operation == "") || operation != "" && *reply.Result.OperationId != operation {
		t.Fatal("native reply lost correlation", err)
	}
	return reply.Result
}

func nativeMutationResult(t *testing.T, out *wire.Outcome, phase string) wire.ComputerConnectorMutationResponse {
	t.Helper()
	var result wire.ComputerConnectorMutationResponse
	if out.Status != "ok" || wire.Validate("ComputerConnectorMutationResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil || result.Phase != phase || result.Publication != "durable" {
		t.Fatal("native mutation did not retain expected phase", out.Status, out.Code)
	}
	return result
}
