// Package session is the typed inbound adapter of the one fresh session: the
// core.fresh.* methods over its owner, and the answer of the guard around every
// method of such a session.
package session

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Owner is the consumer-owned view of the one fresh session.
type Owner interface {
	ReadSessionStatus(context.Context) (*sessionsvc.ReadSessionStatusResult, error)
	CloseSession(context.Context, sessionsvc.CloseSessionCommand) error
	CheckSession(context.Context, sessionsvc.CheckSessionQuery) (*sessionsvc.CheckSessionResult, error)
}

// Server holds the one fresh session.
type Server struct {
	owner Owner
}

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
		out, err := owner.CheckSession(context.Background(), sessionsvc.CheckSessionQuery{Closed: closed()})
		return err == nil && out.Admitted
	}
}
