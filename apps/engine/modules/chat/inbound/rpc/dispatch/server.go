// Package dispatch is the typed inbound adapter of the one sender of queued
// turns. Its caller names the turn, and drives the page only as its browser half
// is asked to.
package dispatch

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the service that sends queued turns.
type Owner interface {
	Send(context.Context, service.SendCommand) (*service.SendResult, error)
}

// Server holds the one sender.
type Server struct{ turns Owner }

// New returns the server over turns.
func New(turns Owner) *Server { return &Server{turns} }

// Register puts the method on server. That publishes nothing: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterDispatchServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The Send leaves the pipe
// reader: the page's own answers arrive on it.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.conversation.dispatch": sending.Effect(refusal).Beside(),
	})
}

// refusal refuses a turn whose command no browser was given. Every other failure
// is unknown, also that of a caller that left: an earlier call may have sent the
// turn.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, client.ErrNotHandedOut) {
		return &envelope.Outcome{Status: "refused", Code: conversation.UnavailableCode}, nil
	}
	return nil, err
}
