// Package launch is the typed inbound adapter of what the desktop asks of one
// launch root: its state, and the one drain an update takes.
package launch

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Lifetime is the owner of the launch root's lifetime as the desktop reads it.
type Lifetime interface {
	Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error)
	Proof(context.Context, app.ProofQuery) (*app.ProofResult, error)
}

// Fence says whether a record of a summary phase stands.
type Fence interface {
	Standing(context.Context, fence.StandingQuery) (*fence.StandingResult, error)
}

// Held keeps the one drain the desktop takes.
type Held interface {
	Drain(context.Context, fence.DrainCommand) (*fence.KeptResult, error)
	Release(context.Context, fence.ReleaseKeptCommand) (*fence.ReleaseKeptResult, error)
}

var (
	_ Lifetime = (*app.Service)(nil)
	_ Fence    = (*fence.Service)(nil)
	_ Held     = (*fence.Kept)(nil)
)

// Server holds the owners of one launch root.
type Server struct {
	lifetime Lifetime
	fence    Fence
	held     Held
}

// New returns the server over the owners.
func New(lifetime Lifetime, fence Fence, held Held) *Server {
	return &Server{lifetime: lifetime, fence: fence, held: held}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterLaunchServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. They are served one after
// another, so nothing else is read while a drain is taken.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.launch.observe": observing.Read(refusal),
		"computer.launch.drain":   draining.Effect(refusal),
		"computer.launch.release": releasing.Effect(refusal),
	})
}
