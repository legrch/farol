// Package launch is the typed inbound adapter of what the desktop asks of one
// launch root.
package launch

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Lifetime is the owner of the launch root's lifetime as the desktop reads it.
type Lifetime interface {
	Observe(context.Context) (capabilityport.LaunchState, error)
}

// Fence says whether a record of a summary phase stands.
type Fence interface {
	Standing(context.Context) (bool, error)
}

var (
	_ Lifetime = (*lifecyclecap.Capability)(nil)
	_ Fence    = (*fencecap.Capability)(nil)
)

// Server holds the owners of one launch root.
type Server struct {
	lifetime Lifetime
	fence    Fence
}

// New returns the server over the owners.
func New(lifetime Lifetime, guard Fence) *Server {
	return &Server{
		lifetime: lifetime,
		fence:    guard,
	}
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
