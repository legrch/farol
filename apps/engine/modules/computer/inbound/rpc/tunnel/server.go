// Package tunnel is the typed inbound adapter of the connector's tunnel client:
// the computer.tunnel.* methods over its one owner. The desktop reads the client
// and probes a file. It configures, starts and stops none.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// tunnels is the owner of the tunnel as the desktop reaches it.
type tunnels interface {
	ProbeTunnel(context.Context, tunnelsvc.ProbeTunnelCommand) (*tunnelsvc.ProbeTunnelResult, error)
	ObserveTunnel(context.Context, tunnelsvc.ObserveTunnelCommand) (*tunnelsvc.ObserveTunnelResult, error)
}

// Checker is the judged health check of the tunnel's owner.
type Checker interface {
	Check(context.Context, string) (*tunnel.Check, error)
}

// Server holds the desktop's use cases of the tunnel and the check of its owner.
type Server struct {
	tunnels tunnels
	checker Checker
}

// New returns the server over the tunnels and their checker.
func New(tunnels tunnels, checker Checker) *Server {
	return &Server{
		tunnels: tunnels,
		checker: checker,
	}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterTunnelServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An observation may wait for
// the next item, so it runs beside the other calls; probes keep their order.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.tunnel.probe":   probing.Read(refusal),
		"computer.tunnel.observe": observing.Read(refusal).Beside(),
	})
}
