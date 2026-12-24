package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// owner is a labelled double of the relay owner: each operation runs the
// supplied step.
type owner struct {
	read        func(relaysvc.ReadCommand) error
	mutate      func(relaysvc.MutateCommand) error
	observe     func(relaysvc.ObserveQuery) (*relaysvc.ObserveResult, error)
	acknowledge func(relaysvc.AcknowledgeCommand) error
	calls       int
}

func (o *owner) Read(_ context.Context, c relaysvc.ReadCommand) (*relaysvc.ReadResult, error) {
	o.calls++
	return &relaysvc.ReadResult{}, o.read(c)
}
func (o *owner) Mutate(_ context.Context, c relaysvc.MutateCommand) (*relaysvc.MutateResult, error) {
	o.calls++
	return &relaysvc.MutateResult{}, o.mutate(c)
}
func (o *owner) Observe(_ context.Context, q relaysvc.ObserveQuery) (*relaysvc.ObserveResult, error) {
	o.calls++
	return o.observe(q)
}
func (o *owner) Acknowledge(_ context.Context, c relaysvc.AcknowledgeCommand) (*relaysvc.AcknowledgeResult, error) {
	o.calls++
	return &relaysvc.AcknowledgeResult{}, o.acknowledge(c)
}

var host = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}

func input() wire.ChatComputerRead {
	return wire.ChatComputerRead{HandleId: "handle", CallId: "call", RelayBinding: strings.Repeat("a", 64), RequestSHA256: strings.Repeat("b", 64), WorkspaceId: "work", RelativePath: "note.md"}
}

func request(operation string, body any) desktop.Request {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return desktop.Request{OperationID: operation, RequestID: "request", Body: raw}
}

func TestMethodsAreTheRelaySurface(t *testing.T) {
	o := &owner{}
	a := New(o, host)
	var got []string
	for name, method := range a.Methods() {
		got = append(got, fmt.Sprintf("%s %t %t", name, method.Concurrent, method.AfterReply == nil))
		for _, bad := range []desktop.Request{{OperationID: "operation", Body: []byte(`{}`)}, {Body: []byte(`{}`)}} {
			out, err := method.Handle(context.Background(), bad)
			if err != nil || out == nil || out.Status == "ok" {
				t.Fatal(name, "accepted an empty body", out, err)
			}
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"chat.computer.edit false true", "chat.computer.mutation.read false true", "chat.computer.read false true", "chat.computer.return false true", "chat.computer.write false true"}) {
		t.Fatal(got)
	}
	if o.calls != 0 || a.Owner() != Owner(o) {
		t.Fatal("refused request reached the owner", o.calls)
	}
}

func TestReceiptKeepsEveryField(t *testing.T) {
	got := receipt(wire.ChatComputerReceipt{ReceiptId: "1", HandleId: "2", CallId: "3", RelayBinding: "4", RequestSHA256: "5", OutputSHA256: "6", OutputBytes: "7"})
	if got != (capability.RelayReceipt{ReceiptID: "1", HandleID: "2", CallID: "3", RelayBinding: "4", RequestSHA256: "5", OutputSHA256: "6", OutputBytes: "7"}) {
		t.Fatal(got)
	}
}

func TestHostServesOnlyItsOwnRoot(t *testing.T) {
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	complete := Host{Facade: true, Peer: peer, Owner: "owner"}
	if err := complete.Serves(peer, "owner"); err != nil {
		t.Fatal(err)
	}
	blind, foreign, stranger := complete, complete, complete
	blind.Facade, foreign.Peer.BackendGeneration, stranger.Owner = false, "other", "other"
	for name, host := range map[string]Host{"facade": blind, "peer": foreign, "owner": stranger} {
		if err := host.Serves(peer, "owner"); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
