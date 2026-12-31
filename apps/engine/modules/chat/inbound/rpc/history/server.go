// Package history is the typed inbound adapter of the retained history: the
// chat.history.* reads over the one reader of this start. Neither carries an
// operation ID, creates a handle or grants Send, Follow, resume or
// acknowledgement.
package history

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// History is the consumer-owned view of the retained-result reader, which checks
// the current read authority and the exact ancestor at every call.
type History interface {
	List(context.Context, uint32) (*handoff.HistoryListing, error)
	Read(context.Context, domainhandoff.HistoryKey) (*domainconversation.Result, error)
}

// Server holds the reader of the retained history.
type Server struct {
	history History
	mapping Mapping
}

// New returns the server over history.
func New(history History, mapping Mapping) *Server { return &Server{history, mapping} }

// Register puts the two reads on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterHistoryServiceHandler(server, s)
}

// Methods are the desktop methods of the opened reads.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.history.list":   listing.Read(refusal),
		"chat.history.result": reading.Read(refusal),
	})
}

// ended answers a call whose caller left before the history was asked.
func ended[Body any](*Body) error { return context.Canceled }
