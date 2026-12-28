// Package mutation is the typed inbound adapter of the writes a connector slot
// serves on its socket: computer.workspace.write, edit, remove and
// mutation.read, over the writes' own durable ledger. A server is of one slot
// and lives as long as it. The contents of files are private: no error names
// them.
package mutation

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// limit is how long a request body may be.
const limit = 512 * 1024

// Server holds what the writes of one slot use.
type Server struct {
	// writes binds the root's current write operations to the slot; it is
	// called once per request and what it returns is not kept.
	writes func() service.Slotted
	slot   capability.Slot
	// check confirms that a request's execution still names the live slot.
	check func(context.Context, domain.Execution) error
}

// New returns the server of slot. connector returns the write operations over
// the root's current state.
func New(connector func() *service.Connector, slot capability.Slot, check func(context.Context, domain.Execution) error) *Server {
	return &Server{writes: func() service.Slotted { return service.For(connector(), slot) }, slot: slot, check: check}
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
func (s *Server) mutate(ctx context.Context, current *computerv1.ConnectorExecution, call, workspace string, op mutationct.Operation) (*computerv1.ConnectorMutationResponse, error) {
	if err := s.check(ctx, execution(current)); err != nil {
		return nil, err
	}
	var command service.ConnectorCommand
	mutationct.FillConnectorCommand(&command, mutationct.ConnectorRequest{WorkspaceID: workspace, Operation: op})
	operation := invocation.Operation(ctx)
	path, _ := target(op)
	out, err := mutationct.ConnectorMutate(s.writes().Mutate(ctx, service.MutateCommand{OperationID: operation, CallID: call,
		Request: command}))
	if err != nil {
		return nil, &explained{err, func(code string) string {
			return authority.WriteRefusalReason(code, s.slot.Sealed(), workspace, path)
		}}
	}
	return MutationResult(s.slot, call, operation, workspace, path, op, out)
}
