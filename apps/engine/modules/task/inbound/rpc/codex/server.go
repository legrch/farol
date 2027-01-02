// Package codex is the typed inbound adapter of the one read of the local Codex
// executables. It carries no path in: where to look is Task's own.
package codex

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	discovercap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/discover"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Discovery looks once.
type Discovery interface {
	Discover(ctx context.Context) (codex.Discovery, error)
}

// Server holds the one search.
type Server struct {
	discovery Discovery
}

// New returns the server over discovery.
func New(discovery Discovery) *Server {
	return &Server{discovery}
}

// Register puts the method on server. That publishes nothing: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterCodexServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The search waits on the
// signature tool, so it runs beside the other calls.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.codex.discover": discovering.Read(unavailable).Beside(),
	})
}

// unavailable answers every failure alike: nothing was found out.
func unavailable(error) (*envelope.Outcome, error) {
	return &envelope.Outcome{
		Status: "unavailable",
		Code:   discovercap.ErrUnbounded.Error(),
	}, nil
}
