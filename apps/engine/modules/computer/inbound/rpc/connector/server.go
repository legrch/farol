// Package connector is the typed inbound adapter of the connector's session: the
// computer.connector.* observations of the one slot. The
// session decides every step. No method opens or closes a slot; the owner of the
// connector's starts and stops does.
//
// The desktop's own pipe has one server, over whatever slot is current, and the
// socket of a slot has its own, which lives as long as that slot.
//
// The package also maps the connector's values, greets and listens on a slot's
// socket and merges the method groups that socket serves. The composition root
// joins the parts of the one session.
package connector

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Session is the owner of the slots as a peer reaches it.
type Session interface {
	Health(context.Context, identity.Binding, string, *connection.Sample) (*sessioncap.HealthResult, error)
	Polling(context.Context, capabilityport.ConnectionPollingParams) (*clientport.ConnectorPolling, error)
	ObserveVerification(context.Context, sessioncap.SlotHandle, identity.Binding) (identity.VerificationState, error)
}

// Server holds the session and the slot its socket belongs to.
type Server struct {
	session Session
	// slot is nil for the desktop's own pipe.
	slot sessioncap.SlotHandle
}

// New returns the server of slot, or that of the desktop's own pipe where slot is
// nil.
func New(liveSession Session, slot sessioncap.SlotHandle) *Server {
	return &Server{
		session: liveSession,
		slot:    slot,
	}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterConnectorServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. None is served beside the
// other calls. The health is numbered on its own.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.connector.health":       judging.Read(refusal).Lane("health"),
		"computer.connector.polling":      polling.Read(refusal),
		"computer.connector.verification": observing.Read(observationRefusal),
	})
}
