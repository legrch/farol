// Package process is the typed inbound adapter of the commands a connector slot
// serves on its socket: computer.process.start, read and cancel, over the
// commands' own durable ledger. A server is of one slot and lives as long as it,
// where the launch selected a shell. Commands and their output are private: no
// error names them.
package process

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// limit is how long a request body may be.
const limit = 512 * 1024

// Server holds what the commands of one slot use.
type Server struct {
	// connector returns the command operations over the root's current state;
	// it is called once per request.
	connector func() *service.Connector
	slot      capability.Slot
	// check confirms that a request's execution still names the live slot.
	check func(context.Context, domain.Execution) error
	// selected is the qualified shell producer.
	selected capability.ShellSelection
}

// New returns the server of slot.
func New(connector func() *service.Connector, slot capability.Slot, check func(context.Context, domain.Execution) error, selected capability.ShellSelection) *Server {
	return &Server{connector: connector, slot: slot, check: check, selected: selected}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterProcessServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Each waits for the root
// and the command's owner, so all run beside the other calls. No operation ID is
// spent here: the commands' ledger keeps them.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.process.start":  starting.Effect(refusal).Beside().Within(limit),
		"computer.process.read":   reading.Read(refusal).Beside().Within(limit),
		"computer.process.cancel": cancelling.Effect(refusal).Beside().Within(limit),
	})
}
