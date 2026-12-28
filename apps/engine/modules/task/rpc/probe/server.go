// Package probe is the typed inbound adapter of the check of one Codex
// executable. The desktop names the file; what runs and what it proves is Task's.
package probe

import (
	"context"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Checks checks one executable.
type Checks interface {
	Check(ctx context.Context, query app.CheckQuery) (*app.CheckResult, error)
}

// Server holds the one check.
type Server struct{ checks Checks }

// New returns the server over checks.
func New(checks Checks) *Server { return &Server{checks} }

// Register puts the method on server. That publishes nothing: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterProbeServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The check stores nothing
// and waits for a program, so it runs beside the other calls.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.codex.probe": checking.Read(refusal).Beside(),
	})
}
