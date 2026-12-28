// Package delivery is the typed inbound adapter of the work that brings updates in
// and removes the images they leave: the release.delivery.* methods. Begin starts
// one piece of it for its owner, Wait follows that piece to its end, and Cancel
// gives up what is still on the network.
package delivery

import (
	"connectrpc.com/connect/v2"
	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/gen/release/v1/releasev1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server gives the commands of both owners to the one service that runs them.
type Server struct {
	works   *work.Service
	updates *owner.Service
	sweeper *sweep.Service
}

// New returns the server over works, which runs what updates and sweeper do.
func New(works *work.Service, updates *owner.Service, sweeper *sweep.Service) *Server {
	return &Server{works: works, updates: updates, sweeper: sweeper}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	releasev1connect.RegisterDeliveryServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An effect carries an
// operation identity, which nothing here deduplicates: the desktop never resends a
// call. Wait and cancel may last, and a cancel that overtakes a begin refuses what
// that would have begun.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"release.delivery.begin":  beginning.Effect(refusal),
		"release.delivery.wait":   waiting.Read(refusal).Beside(),
		"release.delivery.cancel": cancelling.Effect(refusal).Beside(),
	})
}
