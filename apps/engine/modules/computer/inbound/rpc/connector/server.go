// Package connector is the typed inbound adapter of the connector's session: the
// computer.connector.* observations of the one slot and its verification. The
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
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Session is the owner of the slots as a peer reaches it.
type Session interface {
	Health(context.Context, service.HealthQuery) (*service.HealthResult, error)
	Polling(context.Context, service.PollingQuery) (*service.PollingResult, error)
	Verify(context.Context, service.VerifyCommand) (*service.VerifyResult, error)
	ObserveVerification(context.Context, service.ObserveVerificationQuery) (*service.ObserveVerificationResult, error)
}

// Server holds the session and the slot its socket belongs to.
type Server struct {
	session Session
	// slot is nil for the desktop's own pipe.
	slot service.SlotHandle
}

// New returns the server of slot, or that of the desktop's own pipe where slot is
// nil.
func New(session Session, slot service.SlotHandle) *Server {
	return &Server{session: session, slot: slot}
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
		"computer.connector.health":          judging.Read(refusal).Lane("health"),
		"computer.connector.polling":         polling.Read(refusal),
		"computer.connector.verify":          verifying.Read(verificationRefusal),
		"computer.connector.catalogueverify": cataloguing.Read(verificationRefusal),
		"computer.connector.verification":    observing.Read(verificationRefusal),
	})
}
