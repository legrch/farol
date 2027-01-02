// Package archive is the typed inbound adapter of the retired stored replies. It
// implements no history, delivery, handoff, acknowledgement or execution
// interface: a stored reply stays an unconfirmed observation. The active recovery
// reader and confirmed history are separate capabilities that no request can
// select.
package archive

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type archives interface {
	ListArchivedResults(context.Context, archivesvc.ListArchivedResultsQuery) (*archivesvc.ListArchivedResultsResult, error)
	ReadArchivedResult(context.Context, archivesvc.ReadArchivedResultQuery) (*archivesvc.ReadArchivedResultResult, error)
}

// Server holds the service of the retired replies.
type Server struct {
	archives archives
}

func New(archives archives) *Server {
	return &Server{archives}
}

// Register puts the two reads on server. That publishes no method: boot lists
// the procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterArchiveServiceHandler(server, s)
}

// Methods are the desktop methods of the opened reads. They run beside the other
// calls of a connection.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	methods := invocation.Opened(opened, map[string]invocation.Served{
		"chat.retired.list": listing.Read(failed),
		"chat.retired.read": reading.Read(failed),
	})
	for name, method := range methods {
		method.Concurrent = true
		methods[name] = method
	}
	return methods
}
