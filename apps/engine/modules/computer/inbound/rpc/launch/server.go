// Package launch is the typed inbound adapter of what the desktop asks of one
// launch root.
package launch

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecycle "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Lifetime is the owner of the launch root's lifetime as the desktop reads it.
type Lifetime interface {
	Observe(context.Context) (capability.LaunchState, error)
}

// Fence says whether a record of a summary phase stands.
type Fence interface {
	Standing(context.Context) (bool, error)
}

var (
	_ Lifetime = (*lifecycle.Capability)(nil)
	_ Fence    = (*fence.Capability)(nil)
)

// Server holds the owners of one launch root.
type Server struct {
	lifetime Lifetime
	fence    Fence
}

// New returns the server over the owners.
func New(lifetime Lifetime, fence Fence) *Server {
	return &Server{lifetime: lifetime, fence: fence}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterLaunchServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.launch.observe": observing.Read(envelope.Refusal),
	})
}
