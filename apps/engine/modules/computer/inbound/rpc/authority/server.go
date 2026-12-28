// Package authority is the typed inbound adapter of a change of the Computer's
// authority: the computer.authority.* methods over its one owner, one for a command
// of the computer's owner, for a hold that excludes one and for its release.
package authority

import (
	"context"

	"connectrpc.com/connect/v2"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the owner of the authority as the desktop reaches it.
type Owner interface {
	Apply(context.Context, service.ApplyCommand) (*service.ApplyResult, error)
	Acquire(context.Context, service.AcquireCommand) (*service.AcquireResult, error)
	Release(context.Context, service.ReleaseCommand) (*service.ReleaseResult, error)
}

var _ Owner = (*service.Service)(nil)

// Server holds the one owner of the authority.
type Server struct {
	authority Owner
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
}

// New returns the server over authority, whose answers carry what state reads.
func New(authority Owner, state func(context.Context) (*computerv1.SettingsState, error)) *Server {
	return &Server{authority, state}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterAuthorityServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends an effect's
// operation ID before the effect. A change may last as long as a stop or the check of
// a Codex, and neither of
// the others may wait behind it, nor it hold a push of the facts back, so all run
// beside the other calls. A hold belongs to the connection it was taken over.
func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.authority.change":  changing.Once(claim, codeRepeated, refusal).Beside(),
		"computer.authority.hold":    holding.Once(claim, codeRepeated, refusal).Beside().Connected(),
		"computer.authority.release": releasing.Once(claim, codeRepeated, refusal).Beside().Connected(),
	})
}
