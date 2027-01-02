// Package handoff is the typed inbound adapter of the tasks that no Chat turn
// started: the task.handoff.* methods of one connector slot and the task.owner.*
// methods of their owner. Who may ask, and when, is the run's in the handoff
// service.
package handoff

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Tasks are the operations of one connector slot.
type Tasks interface {
	Catalogue(context.Context, handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error)
	List(context.Context, handoffsvc.ListQuery) (*handoffsvc.ListResult, error)
	Status(context.Context, handoffsvc.StatusCommand) (*handoffsvc.StatusResult, error)
	Result(context.Context, handoffsvc.ResultCommand) (*handoffsvc.ResultResult, error)
	Operation(context.Context, handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error)
	Create(context.Context, handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error)
	Message(context.Context, handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error)
	Continue(context.Context, handoffsvc.ContinueCommand) (*handoffsvc.ContinueResult, error)
	Stop(context.Context, handoffsvc.StopCommand) (*handoffsvc.StopResult, error)
}

// Server holds the operations of one connector slot.
type Server struct {
	tasks Tasks
}

// New returns the server over tasks.
func New(tasks Tasks) *Server {
	return &Server{tasks}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterHandoffServiceHandler(server, s)
}

// Methods opens the connector methods granted to this launch.
func Methods(opened map[string]rpc.Method, rights task.HandoffRights) []map[string]envelope.Method {
	return []map[string]envelope.Method{
		envelope.When(rights.See, func() map[string]envelope.Method { return reading(opened) }),
		envelope.When(rights.Creates(), func() map[string]envelope.Method { return starting(opened) }),
		envelope.When(rights.Controls(), func() map[string]envelope.Method { return changing(opened) }),
	}
}

// Read methods end their waits when the connector stops.
func reading(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.handoff.catalogue": cataloguing.Read(refusal).Shared().Settles(),
		"task.handoff.list":      listing.Read(refusal).Shared().Settles(),
		"task.handoff.status":    looking.Read(refusal).Shared().Settles(),
		"task.handoff.result":    resulting.Read(refusal).Shared().Settles(),
		"task.handoff.operation": recalling.Read(refusal).Shared().Settles(),
	})
}

// starting opens just the create method alongside the journal reads.
func starting(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.handoff.create": creating.Effect(refusal).Settles(),
	})
}

// changing opens the controls for an existing task.
func changing(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.handoff.message":  steering.Effect(refusal).Settles(),
		"task.handoff.continue": continuing.Effect(refusal).Settles(),
		"task.handoff.stop":     stopping.Effect(refusal).Settles(),
	})
}

// ended answers a call that ended before the operation was asked: nothing was
// done.
func ended[Body any](*Body) error {
	return domain.ErrUnavailable
}
