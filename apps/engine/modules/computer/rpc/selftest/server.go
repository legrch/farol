// Package selftest is the typed inbound adapter of the connector self-test: the
// computer.selftest.* methods that list, mark, reserve, start and observe one
// self-test of the current connector slot. The self-test service decides every
// step; the adapter selects the slot once per request and shapes the answer.
package selftest

import (
	"context"

	"connectrpc.com/connect/v2"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server selects the current self-test slot, once per well-formed request and
// before any other operation.
type Server struct {
	slot func(context.Context) (*service.Slot, error)
}

// New returns the server over the selection of a slot.
func New(slot func(context.Context) (*service.Slot, error)) *Server { return &Server{slot: slot} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterSelfTestServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. All run beside the other
// calls. The operation ID of an effect is not spent here: it names the durable
// parent, and its owner judges a repeated one.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.selftest.marker.history": listingMarkers.Read(refusal).Beside(),
		"computer.selftest.marker.begin":   beginning.Effect(refusal).Beside(),
		"computer.selftest.history":        listing.Read(refusal).Beside(),
		"computer.selftest.reserve":        reserving.Effect(refusal).Beside(),
		"computer.selftest.start":          starting.Effect(refusal).Beside(),
		"computer.selftest.observe":        observing.Read(refusal).Beside(),
	})
}

// selected is the slot of one request. One that cannot be selected is the store
// unavailable.
func (s *Server) selected(ctx context.Context) (*service.Slot, error) {
	slot, err := s.slot(ctx)
	if err != nil {
		return nil, errUnavailable
	}
	return slot, nil
}
