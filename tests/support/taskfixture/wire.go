package taskfixture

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
func TaskWireOptional(value string) *string {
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

func WireTestID(sequence int) string {
	return "desktop-call:" + wireTestNonce + ":" + strconv.Itoa(sequence)
}

type TaskWireTestPeer struct {
	Frames   []taskWireTestFrame
	T        *testing.T
	In       *io.PipeWriter
	Out      *io.PipeReader
	sequence int
	Scope    wire.Context
	// Rewrite, when set, turns a request body into the one that is sent.
	Rewrite func(method, body string) string
}

func TaskWireTestConnectMethods(t *testing.T, methods map[string]envelope.Method, peer wire.Context) *TaskWireTestPeer {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    "task-fixture",
		ProfileID:  peer.ProfileId,
		Generation: peer.BackendGeneration,
		Methods:    methods,
	})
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
	p := &TaskWireTestPeer{
		T:     t,
		In:    send,
		Out:   receive,
		Scope: peer,
	}
	response := p.Call("core.handshake", "", fmt.Sprintf(`{"protocolMajor":2,"protocolMinor":0,"buildId":"task-fixture","profileId":%q}`, peer.ProfileId))
	if response.Result == nil || response.Result.Status != "ok" {
		t.Fatal("handshake", response)
	}
	return p
}

// nextID consumes the connection's next sequence for a hand-written frame.
func (p *TaskWireTestPeer) NextID() string {
	p.sequence++
	return WireTestID(p.sequence)
}

func (p *TaskWireTestPeer) Call(method, operation, body string) wire.Response {
	p.T.Helper()
	p.sequence++
	if p.Rewrite != nil {
		body = p.Rewrite(method, body)
	}
	var scope *wire.Context
	if method != "core.handshake" {
		copy := p.Scope
		scope = &copy
	}
	request := wire.Request{
		Jsonrpc: "2.0",
		Id:      WireTestID(p.sequence),
		Method:  method,
		Params: wire.Call{
			Context:     scope,
			OperationId: TaskWireOptional(operation),
			Body:        json.RawMessage(body),
		},
	}
	raw, err := json.Marshal(request)
	if err != nil {
		p.T.Fatal(err)
	}
	if err = ipc.WriteFrame(p.In, raw); err != nil {
		p.T.Fatal("write", err)
	}
	raw, err = ipc.ReadFrame(p.Out)
	if err != nil {
		p.T.Fatal("read", err)
	}
	if ipc.ValidateJSON(raw) != nil || wire.Validate("Response", raw) != nil {
		p.T.Fatal("invalid response", string(raw))
	}
	var response wire.Response
	if err = json.Unmarshal(raw, &response); err != nil {
		p.T.Fatal(err)
	}
	if response.Id == nil {
		// An unparseable frame names no request, so it consumed no sequence.
		p.sequence--
	}
	p.Frames = append(p.Frames, taskWireTestFrame{
		Method:   method,
		Response: append(json.RawMessage(nil), raw...),
	})
	return response
}

func TaskWireTestData[T any](t *testing.T, response wire.Response, shape string) T {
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
