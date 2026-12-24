package container

// CPU aggregate through the actual common framed Server and selected Task
// facade. Only native provider/storage/authority boundaries are scripted.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// Framed requests omit an absent operation ID.
func taskWireOptional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

type taskWireTestFrame struct {
	Method   string          `json:"method"`
	Response json.RawMessage `json:"response"`
}

// Every ordinary request on a framed test connection carries the next
// sequence under one connection nonce; a new connection starts again at 1.
const wireTestNonce = "c0000000-0000-4000-8000-000000000001"

func wireTestID(sequence int) string {
	return "desktop-call:" + wireTestNonce + ":" + strconv.Itoa(sequence)
}

type taskWireTestPeer struct {
	frames   []taskWireTestFrame
	t        *testing.T
	in       *io.PipeWriter
	out      *io.PipeReader
	sequence int
	scope    wire.Context
}

func taskWireTestConnectMethods(t *testing.T, methods map[string]envelope.Method, peer wire.Context) *taskWireTestPeer {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{BuildID: "task-fixture", ProfileID: peer.ProfileId, Generation: peer.BackendGeneration, Methods: methods})
	if err != nil {
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("CPU framed server did not close")
		}
	})
	p := &taskWireTestPeer{t: t, in: send, out: receive, scope: peer}
	response := p.call("core.handshake", "", fmt.Sprintf(`{"protocolMajor":2,"protocolMinor":0,"buildId":"task-fixture","profileId":%q}`, peer.ProfileId))
	if response.Result == nil || response.Result.Status != "ok" {
		t.Fatal("handshake", response)
	}
	return p
}

// nextID consumes the connection's next sequence for a hand-written frame.
func (p *taskWireTestPeer) nextID() string {
	p.sequence++
	return wireTestID(p.sequence)
}

func (p *taskWireTestPeer) call(method, operation, body string) wire.Response {
	p.t.Helper()
	p.sequence++
	var scope *wire.Context
	if method != "core.handshake" {
		copy := p.scope
		scope = &copy
	}
	request := wire.Request{Jsonrpc: "2.0", Id: wireTestID(p.sequence), Method: method, Params: wire.Call{Context: scope, OperationId: taskWireOptional(operation), Body: json.RawMessage(body)}}
	raw, err := json.Marshal(request)
	if err != nil {
		p.t.Fatal(err)
	}
	if err = ipc.WriteFrame(p.in, raw); err != nil {
		p.t.Fatal("write", err)
	}
	raw, err = ipc.ReadFrame(p.out)
	if err != nil {
		p.t.Fatal("read", err)
	}
	if ipc.ValidateJSON(raw) != nil || wire.Validate("Response", raw) != nil {
		p.t.Fatal("invalid response", string(raw))
	}
	var response wire.Response
	if err = json.Unmarshal(raw, &response); err != nil {
		p.t.Fatal(err)
	}
	if response.Id == nil {
		// An unparseable frame names no request, so it consumed no sequence.
		p.sequence--
	}
	p.frames = append(p.frames, taskWireTestFrame{Method: method, Response: append(json.RawMessage(nil), raw...)})
	return response
}

func taskWireTestData[T any](t *testing.T, response wire.Response, shape string) T {
	t.Helper()
	var out T
	if response.Result == nil || response.Result.Status != "ok" || wire.Validate(shape, response.Result.Data) != nil {
		t.Fatalf("%s response=%+v fault=%+v", shape, response.Result, response.Error)
	}
	if err := json.Unmarshal(response.Result.Data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
