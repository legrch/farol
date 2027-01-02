// Package browse is the typed inbound adapter of the owner's look into an
// approved folder: computer.settings.list over its one owner.
package browse

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// listings reads an approved folder under the publication its caller holds.
type listings interface {
	ListFolder(context.Context, browsesvc.ListFolderCommand) (*browsesvc.ListFolderResult, error)
}

// Server holds the one owner of the listing.
type Server struct {
	listings listings
}

// New returns the server over listings.
func New(listings listings) *Server {
	return &Server{listings: listings}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterBrowseServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. A listing waits for the
// disk, so it runs beside the other calls: a withdrawal is never queued behind it.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.settings.list": listing.Read(refusal).Beside(),
	})
}
