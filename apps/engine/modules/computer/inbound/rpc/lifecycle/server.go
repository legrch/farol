// Package lifecycle is the typed inbound adapter of the membership of one
// connection: the computer.member.* methods, and the one interceptor by which
// every other method of the connection asks the membership. The lifetime's owner
// decides; here stands only what each method is to it.
//
// A connection has a server of its own, which lives as long as it does: its
// first call makes it a member, and its end has to find that very membership,
// without a call to find it by.
package lifecycle

import (
	"context"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Membership is that of the server's connection.
type Membership interface {
	Admit(context.Context, app.AdmitCommand) (*app.AdmitResult, error)
	Depart(context.Context, app.DepartCommand) (*app.DepartResult, error)
	Watch(context.Context, app.WatchQuery) (*app.WatchResult, error)
}

var _ Membership = (*app.Service)(nil)

// Server holds the membership of one connection.
type Server struct{ membership Membership }

// New returns the server of the connection that has membership.
func New(membership Membership) *Server {
	return &Server{membership: membership}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterMemberServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The observation is served
// ahead, so a member hears a Stop whatever it has under way.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.member.join":    joining.Read(envelope.Refusal),
		"computer.member.leave":   whole(leaving.Read(envelope.Refusal)),
		"computer.member.observe": ahead(observing.Read(envelope.Refusal)),
	})
}

// whole serves a call to its end though its caller is gone. A member that said
// that nothing of it is left has left; its connection may close behind it.
func whole(serve invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		served := serve(method)
		handle := served.Handle
		served.Handle = func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithoutCancel(ctx), r)
		}
		return served
	}
}

// ahead serves a waiting read as soon as it arrives.
func ahead(serve invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		served := serve(method)
		served.Ahead = true
		return served
	}
}
