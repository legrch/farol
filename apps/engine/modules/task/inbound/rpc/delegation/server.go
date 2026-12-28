// Package delegation is the typed inbound adapter of the coding task of one
// selected Chat turn: ten task.* methods, routed by the handle of the turn. It
// calls the Task contracts and maps their answers.
//
// Beside the server stand the selected turn, the address book of the turns and
// what composes the runtime of one: an import rule lets no infra package use the
// services that it joins.
package delegation

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Turns finds the selected turn behind a handle. Surface is the one there is.
type Turns interface {
	turn(ctx context.Context, handle string) (*Ingress, error)
	effect(ctx context.Context, handle, deadlineMillis string) (*Ingress, context.Context, context.CancelFunc, error)
}

// Server holds the address book of the selected turns. Root owns selection and
// lifetime; no request can supply an owner, route, epoch, model or grant.
type Server struct{ turns Turns }

// New returns the server over turns.
func New(turns Turns) *Server { return &Server{turns} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterDelegationServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. None is served beside the
// other calls. The journal knows an operation ID that comes again.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.resolve":          resolving.Read(refusal),
		"task.create":           creating.Effect(refusal),
		"task.continue":         continuing.Effect(refusal),
		"task.resume":           resuming.Effect(refusal),
		"task.message":          steering.Effect(refusal),
		"task.observe":          observing.Read(refusal),
		"task.status":           looking.Read(refusal),
		"task.result":           resulting.Read(refusal),
		"task.operation.status": recalling.Read(refusal),
		"task.observation.read": paging.Read(refusal),
	})
}
