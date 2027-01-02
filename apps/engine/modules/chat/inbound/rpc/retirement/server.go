// Package retirement is the typed inbound adapter of the clean retirement of one
// backend: the core.retirement.* methods over its one owner.
package retirement

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Retirement is the consumer-owned view of the one retirement of a backend.
type Retirement interface {
	PrepareRetirement(context.Context, retirementsvc.PrepareRetirementCommand) (*retirementsvc.PrepareRetirementResult, error)
	AcknowledgeRetirement(context.Context, retirementsvc.AcknowledgeRetirementCommand) (*retirementsvc.AcknowledgeRetirementResult, error)
}

// Server holds the one retirement of a backend.
type Server struct {
	owner Retirement
}

// New returns the server over owner.
func New(owner Retirement) *Server {
	return &Server{owner}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterRetirementServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Both run beside the other
// calls: preparing drains owners that still need replies from the desktop.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"core.retirement.prepare": preparing.Effect(refusal).Beside(),
		"core.retirement.ack":     acknowledging.Effect(refusal).Beside(),
	})
}

// ended answers a call that ended before the owner was asked. The caller may
// have asked before, so nothing is said of what was done.
func ended[Body any](*Body) error {
	return domain.ErrHandoffUnknown
}
