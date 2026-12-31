// Package host is the typed inbound adapter of the facts only the desktop
// knows: one method pushes them whole, two enter and leave a task or an edit.
//
// The three methods never block and are never refused for backpressure, but each
// is served after every earlier request that is not Concurrent: a push that
// follows the answer of another command is taken after it, and a leave after its
// enter. So a long call must stay Concurrent, or a Quit's push waits behind it.
package host

import (
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// codeRepeated answers an operation ID already consumed.
const codeRepeated = "computer_desktop_repeated"

// Server holds the one owner of the facts.
type Server struct{ owner *app.Capability }

// New returns the server over owner.
func New(owner *app.Capability) *Server {
	return &Server{owner}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterHostServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Each spends its operation
// ID before it has any effect, in a set that they alone share and that lives as
// long as they do.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	claim := ledger()
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.desktop.facts": pushing.Once(claim, codeRepeated, refusal),
		"computer.desktop.enter": entering.Once(claim, codeRepeated, refusal),
		"computer.desktop.leave": leaving.Once(claim, codeRepeated, refusal),
	})
}

// ledger spends operation IDs, each once.
func ledger() func(string) error {
	var mu sync.Mutex
	claimed := fence.New()
	return func(operation string) error {
		mu.Lock()
		defer mu.Unlock()
		return claimed.Claim(operation)
	}
}
