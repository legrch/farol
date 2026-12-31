// Package session is the typed inbound adapter of the one fresh session: the
// core.fresh.* methods over its owner, and the answer of the guard around every
// method of such a session.
package session

import (
	"context"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the consumer-owned view of the one fresh session.
type Owner interface {
	Status(context.Context, app.StatusQuery) (*app.StatusResult, error)
	Close(context.Context, app.CloseCommand) (*app.CloseResult, error)
	Admitted(context.Context, app.AdmittedQuery) (*app.AdmittedResult, error)
}

// Server holds the one fresh session.
type Server struct{ owner Owner }

// New returns the server over owner.
func New(owner Owner) *Server {
	return &Server{owner}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterSessionServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. owner is the one that the
// server was made of: it also answers a close that the wire does not admit.
func Methods(opened map[string]rpc.Method, owner Owner) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"core.fresh.status": reading.Read(unread),
		"core.fresh.close":  drained(owner),
	})
}

// Admitted is the question of the guard around every method of a fresh session,
// before and after its handler. closed reports the lifetime of the backend.
func Admitted(owner Owner, closed func() bool) func() bool {
	return func() bool {
		out, err := owner.Admitted(context.Background(), app.AdmittedQuery{Closed: closed()})
		return err == nil && out.Admitted
	}
}

// ended answers a call whose caller left before the session was asked.
func ended[Body any](*Body) error {
	return context.Canceled
}
