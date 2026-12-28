// Package turn is the typed inbound adapter of the live conversation turns: the
// chat.conversation.* methods over their one owner and the one sender of its queued
// turns. It keeps no turn itself.
package turn

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Steps takes the next page step of a turn.
type Steps interface {
	Observe(context.Context, dispatch.ObserveCommand) (*dispatch.ObserveResult, error)
}

// Server holds the one owner of the live turns and what takes their page steps.
type Server struct {
	turns *turnsvc.Service
	steps Steps
}

// New returns the server over turns and their steps.
func New(turns *turnsvc.Service, steps Steps) *Server { return &Server{turns, steps} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterTurnServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Only the observation runs
// beside the other calls, also where it sends: it waits for the page, whose answers
// arrive on the pipe.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.conversation.start":      starting.Effect(refusal),
		"chat.conversation.create":     creating.Effect(uncreated),
		"chat.conversation.observe":    observing.Effect(refusal).Beside(),
		"chat.conversation.state":      stating.Read(unread),
		"chat.conversation.result":     reading.Read(unread),
		"chat.conversation.events":     listing.Read(unread),
		"chat.conversation.result.ack": acknowledging.Effect(refusal),
		"chat.conversation.frame.ack":  framing.Effect(refusal),
	})
}
