// Package mutation is the typed inbound adapter of the writes a connector slot
// serves on its socket: computer.workspace.write, edit, remove and
// mutation.read, over the writes' own durable ledger. A server is of one slot
// and lives as long as it. The contents of files are private: no error names
// them.
package mutation

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// limit is how long a request body may be.
const limit = 512 * 1024

// Server holds what the writes of one slot use.
type Server struct {
	// writes binds the root's current write operations to the slot; it is
	// called once per request and what it returns is not kept.
	writes func() mutationsvc.Slotted
	slot   capabilityport.Slot
	// check confirms that a request's execution still names the live slot.
	check func(context.Context, identity.Execution) error
}

// New returns the server of slot. connector returns the write operations over
// the root's current state.
func New(connector func() *mutationsvc.Service, slot capabilityport.Slot, check func(context.Context, identity.Execution) error) *Server {
	return &Server{
		writes: func() mutationsvc.Slotted { return mutationsvc.For(connector(), slot) },
		slot:   slot,
		check:  check,
	}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterMutationServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Each waits for the root
// and the folder, so all run beside the other calls. No operation ID is spent
// here: the writes' ledger keeps them.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.workspace.write":         writing.Effect(refusal).Beside().Within(limit),
		"computer.workspace.edit":          editing.Effect(refusal).Beside().Within(limit),
		"computer.workspace.remove":        removing.Effect(refusal).Beside().Within(limit),
		"computer.workspace.mutation.read": reading.Read(refusal).Beside().Within(limit),
	})
}

// mutate runs one effect once, after the check that the slot still is the live
// one. A refused write is told why.
func (s *Server) mutate(ctx context.Context, current *computerv1.ConnectorExecution, call, workspace string, op mutation.Operation) (*computerv1.ConnectorMutationResponse, error) {
	if err := s.check(ctx, execution(current)); err != nil {
		return nil, err
	}
	command := mutationsvc.ConnectorCommand{
		WorkspaceID: workspace,
		Operation:   op,
	}
	operation := invocation.Operation(ctx)
	path, _ := target(op)
	out, err := s.writes().Mutate(ctx, mutationsvc.MutateCommand{
		OperationID: operation,
		CallID:      call,
		Request:     command,
	})
	var held *mutation.ConnectorOutcome
	if out != nil {
		held = out.Response
	}
	held, err = connectorAnswered(held, out != nil, err)
	if err != nil {
		return nil, &explained{err, func(code string) string {
			return authority.WriteRefusalReason(code, s.slot.Sealed(), workspace, path)
		}}
	}
	return MutationResult(s.slot, call, operation, workspace, path, op, held)
}
