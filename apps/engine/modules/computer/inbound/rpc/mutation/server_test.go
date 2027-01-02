package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// An invented text in the place of a file's content.
const private = "fixture-private-content"

type slotStub struct{}

func (slotStub) Background(capabilityport.Execution) capabilityport.Execution { return nil }
func (slotStub) Host() connector.Host                                         { return connector.Host{} }
func (slotStub) Publication() identity.Publication {
	return identity.Publication{Generation: "3"}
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
	return identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "4",
	}
}
func (slotStub) Commands() authority.Commands                    { return authority.NoCommands }
func (slotStub) Sealed() authority.Approval                      { return authority.Approval{} }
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

// route are the methods over a root without a mutation owner, opened as boot
// does.
func route(t *testing.T) *routed {
	t.Helper()
	r := &routed{}
	server := connect.NewServer()
	slot := slotStub{}
	New(func() mutationsvc.Slotted {
		r.built++
		return mutationsvc.For(mutationsvc.New(mutationsvc.Deps{
			Valid:       envelope.ValidID,
			Unavailable: workspace.Unavailable,
		}), slot)
	}, slot, func(context.Context, identity.Execution) error {
		r.checked++
		return r.fails
	}).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.MutationServiceWriteProcedure, computerv1connect.MutationServiceEditProcedure,
		computerv1connect.MutationServiceRemoveProcedure, computerv1connect.MutationServiceReadProcedure)
	if err != nil {
		t.Fatal(err)
	}
	r.methods = Methods(opened)
	return r
}

var effects = []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.remove"}

// bodies is one admitted body of every method.
func bodies() map[string]any {
	execution := wire.ComputerConnectorExecution{
		OwnerId:       "owner",
		SessionId:     "session",
		TaskId:        "task",
		TaskEpoch:     "1",
		ParticipantId: "participant",
		TurnId:        "turn",
		Generation:    "2",
	}
	hash := strings.Repeat("a", 64)
	return map[string]any{
		"computer.workspace.write": wire.ComputerConnectorWrite{
			Execution:    execution,
			CallId:       "call",
			WorkspaceId:  "work",
			RelativePath: "note.md",
			Content:      private,
		},
		"computer.workspace.edit": wire.ComputerConnectorEdit{
			Execution:      execution,
			CallId:         "call",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: hash,
			Edits:          []wire.ComputerTextEdit{{OldText: private, NewText: ""}},
		},
		"computer.workspace.remove": wire.ComputerConnectorRemove{
			Execution:      execution,
			CallId:         "call",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: hash,
		},
		"computer.workspace.mutation.read": wire.ComputerConnectorMutationRead{
			Execution:    execution,
			CallId:       "call",
			WorkspaceId:  "work",
			RelativePath: "note.md",
			OperationId:  "operation",
		},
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
		t.Fatal(name, "names the content of a file")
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
		}{{operationOf(name), []byte("{")}, {operationOf(name), []byte(`{}`)}, {operationOf(name), long}, {other, encoded(t, body)}} {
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
		if out != nil || !errors.Is(err, context.Canceled) || r.built != 0 || r.checked != 0 {
			t.Fatal(name, out, err)
		}
	}
}

func TestAStaleSlotRunsNothingAndAnUnownedRootRefuses(t *testing.T) {
	for name, body := range bodies() {
		r := route(t)
		r.fails = authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		out, err := r.call(t, t.Context(), name, operationOf(name), encoded(t, body))
		if err != nil || out.Status != "refused" || out.Code != "AUTHORITY_EXPIRED" || r.built != 0 || r.checked != 1 {
			t.Fatal(name, out, err)
		}
		r.fails = nil
		out, err = r.call(t, t.Context(), name, operationOf(name), encoded(t, body))
		if err != nil || out.Status != "refused" || out.Code == "" || out.RefusalReason != "" || r.built != 1 || r.checked != 2 {
			t.Fatal(name, out, err)
		}
		// An error that is no failure of the module stays one.
		r.fails = errors.New("raw")
		if out, err = r.call(t, t.Context(), name, operationOf(name), encoded(t, body)); out != nil || !errors.Is(err, r.fails) || r.built != 1 {
			t.Fatal(name, out, err)
		}
	}
}

// Nothing is bound while the socket is made: each request takes the owner the
// root has then.
func TestEveryRequestBindsTheCurrentOwner(t *testing.T) {
	r, name := route(t), "computer.workspace.mutation.read"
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
