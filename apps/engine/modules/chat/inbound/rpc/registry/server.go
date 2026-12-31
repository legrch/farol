// Package registry is the typed inbound adapter of the live tasks, the ChatGPT
// tabs: the task.registry.* and task.context.* methods over the one owner of
// their state. No task.registry method is concurrent, so their answers leave in
// the order of the revisions they carry. The desktop app's task owner is their
// caller.
package registry

import (
	"context"

	"connectrpc.com/connect/v2"
	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server holds the one owner of the live tasks.
type Server struct{ tasks *owner.Service }

// New returns the server over tasks.
func New(tasks *owner.Service) *Server {
	return &Server{tasks}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterRegistryServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An effect carries an
// operation ID, which nothing here deduplicates: a lost answer is never resent.
// The registry's own are served one at a time; the two of the contexts may wait
// for the execution fence, so they run beside the other calls.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.registry.open":      opening.Effect(refusal),
		"task.registry.read":      reading.Read(refusal),
		"task.registry.admit":     admitting.Effect(refusal),
		"task.registry.cancel":    cancelling.Effect(refusal),
		"task.registry.cancelled": finishing.Effect(refusal),
		"task.registry.observe":   observing.Effect(refusal),
		"task.registry.edit":      editing.Effect(refusal),
		"task.registry.close":     closing.Effect(refusal),
		"task.registry.drain":     draining.Effect(refusal),
		"task.registry.steps":     judging.Read(refusal),
		"task.context.recover":    recovering.Effect(refusal).Beside(),
		"task.context.delete":     deleting.Effect(refusal).Beside(),
	})
}

// ended answers a call that ended before the owner was asked: nothing was done.
func ended[Body any](*Body) error {
	return context.Canceled
}
