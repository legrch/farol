package process

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/commandfixture"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// An invented text in the place of a command and its input.
const private = "fixture-private-command"

type slotStub struct {
	commands authority.Commands
}

func (slotStub) Background(capabilityport.Execution) capabilityport.Execution { return nil }
func (slotStub) Host() connector.Host {
	return connector.Host{}
}
func (slotStub) Publication() identity.Publication {
	return identity.Publication{}
}
func (slotStub) Execution() identity.Execution {
	return identity.Execution{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        "task",
		TaskEpoch:     "1",
		ParticipantID: "participant",
		TurnID:        "turn",
		Generation:    "2",
	}
}
func (slotStub) Binding() identity.Binding {
	return identity.Binding{}
}
func (s slotStub) Commands() authority.Commands { return s.commands }
func (s slotStub) Sealed() authority.Approval {
	return authority.Approval{Commands: s.commands}
}
func (slotStub) Routed() bool                                    { return false }
func (slotStub) Ready() bool                                     { return false }
func (slotStub) Current(context.Context, func(bool) error) error { return nil }
func (slotStub) Admit(context.Context, authority.Capability) (capabilityport.Execution, error) {
	return nil, errors.New("unused")
}

type routed struct {
	methods map[string]envelope.Method
	// built and checked count the owners and the checks that were asked.
	built   int
	checked int
	// fails is what the check of the slot answers.
	fails error
}

// route are the methods over a root without a command ledger, opened as boot
// does.
func route(t *testing.T) *routed {
	return routeWith(t, slotStub{})
}

func routeWith(t *testing.T, slot slotStub) *routed {
	t.Helper()
	r := &routed{}
	server := connect.NewServer()
	selected := refusedShell{t: t}
	New(func() processsvc.Slotted {
		r.built++
		return processsvc.For(unledgered(), slot, selected)
	}, slot, func(context.Context, identity.Execution) error {
		r.checked++
		return r.fails
	}).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.ProcessServiceStartProcedure,
		computerv1connect.ProcessServiceListProcedure, computerv1connect.ProcessServiceInputProcedure, computerv1connect.ProcessServiceReadProcedure, computerv1connect.ProcessServiceCancelProcedure)
	if err != nil {
		t.Fatal(err)
	}
	r.methods = Methods(opened)
	return r
}

// unledgered are the operations of a root without a command ledger.
func unledgered() *processsvc.Service {
	commands := commandcap.New(commandcap.Deps{Writer: computerfixture.Commands(func() commandcap.Writer { return commandcap.Writer{} })})
	return processsvc.New(processsvc.Deps{
		Commands: commands,
		Filter:   failingMask{},
		Timers:   commandfixture.Timers{},
		Slots:    make(chan struct{}, 1),
	})
}

// failingMask withholds every audit text.
type failingMask struct{}

func (failingMask) Mask(string) (string, error) {
	return "", errors.New("withheld")
}

var effects = []string{"computer.process.input", "computer.process.start", "computer.process.cancel"}

var current = wire.ComputerConnectorExecution{
	OwnerId:       "owner",
	SessionId:     "session",
	TaskId:        "task",
	TaskEpoch:     "1",
	ParticipantId: "participant",
	TurnId:        "turn",
	Generation:    "2",
}

func startBody() wire.ComputerConnectorProcessStart {
	input := private
	return wire.ComputerConnectorProcessStart{
		Execution:   current,
		CallId:      "call",
		WorkspaceId: new("work"),
		RelativeCwd: ".",
		Command:     private,
		Stdin:       &input,
		Write:       new(false),
	}
}

func readBody() wire.ComputerConnectorProcessRead {
	return wire.ComputerConnectorProcessRead{
		Execution:    current,
		CallId:       "call",
		OperationId:  "original",
		Handle:       "handle",
		StdoutOffset: "0",
		StderrOffset: "0",
	}
}

func cancelBody() wire.ComputerConnectorProcessCancel {
	return wire.ComputerConnectorProcessCancel{
		Execution:   current,
		CallId:      "call",
		OperationId: "original",
		Handle:      "handle",
	}
}

// bodies is one admitted body of every method.
func bodies() map[string]any {
	return map[string]any{
		"computer.process.list": wire.ComputerConnectorProcessList{Execution: current, CallId: "call"},
		"computer.process.input": wire.ComputerConnectorProcessInput{
			Execution:   current,
			CallId:      "call",
			OperationId: "original",
			Handle:      "handle",
			Text:        private,
		},
		"computer.process.start":  startBody(),
		"computer.process.read":   readBody(),
		"computer.process.cancel": cancelBody(),
	}
}

func (r *routed) call(t *testing.T, ctx context.Context, name, operation string, body []byte) (*envelope.Outcome, error) {
	t.Helper()
	out, err := r.methods[name].Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        body,
	})
	if said, _ := json.Marshal(out); strings.Contains(string(said), private) || err != nil && strings.Contains(err.Error(), private) {
		t.Fatal(name, "names a command")
	}
	return out, err
}

func encoded(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func operationOf(name string) string {
	if slices.Contains(effects, name) {
		return "operation"
	}
	return ""
}

func TestEveryMethodIsServedBesideTheOthers(t *testing.T) {
	r := route(t)
	if len(r.methods) != len(bodies()) {
		t.Fatal(r.methods)
	}
	for name := range bodies() {
		if method := r.methods[name]; !method.Concurrent || wire.RequiresOperationID(name) != slices.Contains(effects, name) {
			t.Error(name)
		}
	}
}

func TestAnInvalidBodyReachesNoOwner(t *testing.T) {
	r := route(t)
	for name, body := range bodies() {
		other := "operation"
		if operationOf(name) != "" {
			other = ""
		}
		long := append(encoded(t, body), strings.Repeat(" ", limit)...)
		for _, tc := range []struct {
			operation string
			body      []byte
		}{{operationOf(name), []byte("{")}, {operationOf(name), []byte(`{}`)}, {operationOf(name), []byte(`[]`)}, {operationOf(name), long}, {other, encoded(t, body)}} {
			out, err := r.call(t, t.Context(), name, tc.operation, tc.body)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || r.built != 0 || r.checked != 0 {
				t.Fatal(name, out, err)
			}
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	r := route(t)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range bodies() {
		out, err := r.call(t, gone, name, operationOf(name), encoded(t, body))
		if out != nil || err != context.Canceled || r.built != 0 || r.checked != 0 {
			t.Fatal(name, out, err)
		}
	}
}

// The reads and the cancel are checked before their owner. The start hands its
// check to the owner, which asks it once, before its ledger and any command.
func TestAStaleSlotAndAnUnownedRootRunNothing(t *testing.T) {
	for _, name := range []string{"computer.process.read", "computer.process.cancel"} {
		r := route(t)
		r.fails = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name]))
		if err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" || r.built != 0 || r.checked != 1 {
			t.Fatal(name, out, err)
		}
		// A method's own cancellation is an unknown outcome of a command.
		r.fails = context.Canceled
		out, err = r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name]))
		if err != nil || out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" || r.built != 0 {
			t.Fatal(name, out, err)
		}
	}
	for name, body := range bodies() {
		r := route(t)
		out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, body))
		if err != nil || out.Status == "ok" || out.Code == "" || r.built != 1 || r.checked != 1 {
			t.Fatal(name, out, err)
		}
	}
	r := route(t)
	r.fails = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	out, err := r.call(t, t.Context(), "computer.process.start", "operation", encoded(t, startBody()))
	if err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" || r.built != 1 || r.checked != 1 {
		t.Fatal("a start over a stale slot", out, err)
	}
}

// Nothing is bound while the socket is made: each request takes the owner the
// root has then.
func TestEveryRequestBindsTheCurrentOwner(t *testing.T) {
	r, name := route(t), "computer.process.read"
	if r.built != 0 {
		t.Fatal("an owner was bound before a request")
	}
	for request := 1; request <= 2; request++ {
		if _, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, bodies()[name])); err != nil || r.built != request {
			t.Fatal(request, r.built, err)
		}
	}
}

func (slotStub) ConnectionID() string { return "chatgpt" }

type refusedShell struct {
	t *testing.T
}

func (s refusedShell) Select(context.Context, capabilityport.SelectShellParams) (*capabilityport.SelectShellResult, error) {
	s.t.Fatal("a command was prepared")
	return nil, nil
}
