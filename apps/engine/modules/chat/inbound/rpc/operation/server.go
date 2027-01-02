// Package operation is the typed inbound adapter of the ledger of one-shot ChatGPT
// operations: the chat.operation.* methods over its one owner. None of them is
// concurrent, so the answers leave in the order of the changes. The desktop
// app's operation ledger is their caller.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written.
//
// What is prepared, sent and retained is written in process by the owners of the
// operations: a desktop call could otherwise grant a Send past their rules.
package operation

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ledgercap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type operations interface {
	AcknowledgeOperation(context.Context, operationsvc.AcknowledgeOperationCommand) (*operationsvc.AcknowledgeOperationResult, error)
	ReadOperation(context.Context) (*operationsvc.ReadOperationResult, error)
	RecoverOperations(context.Context, operationsvc.RecoverOperationsCommand) (*operationsvc.RecoverOperationsResult, error)
}

// Server holds the one owner of the ledger.
type Server struct {
	operations operations
}

func New(operations operations) *Server {
	return &Server{operations}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterOperationServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.operation.acknowledge": acknowledging.Effect(envelope.Refusal),
		"chat.operation.recover":     recovering.Effect(envelope.Refusal),
		"chat.operation.read":        reading.Read(envelope.Refusal),
	})
}

// ended is the refusal of a call that ended before the ledger was asked: the
// ledger's own answer to a caller that left, and nothing was written.
func ended[Body any](*Body) error {
	return ledgercap.ErrUnavailable
}
