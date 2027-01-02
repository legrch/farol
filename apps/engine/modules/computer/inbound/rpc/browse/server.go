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

// Folders reads an approved folder under the publication its caller holds.
type Folders interface {
	List(context.Context, browsesvc.ListCommand) (*browsesvc.ListResult, error)
}

var _ Folders = (*browsesvc.Service)(nil)

// Server holds the one owner of the listing.
type Server struct {
	folders Folders
}

// New returns the server over folders.
func New(folders Folders) *Server {
	return &Server{folders: folders}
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
