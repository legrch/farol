// Package selection is the typed inbound adapter of the one selected Codex turn,
// as one connector slot reads it. The slot decides what it is sealed to and when
// it may be read.
package selection

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const method = "task.codex.selected.read"

// Slot is the sealed read of one connector slot.
type Slot interface {
	Published() peer.SelectedPublication
	Read(context.Context, app.ReadQuery) (*app.ReadResult, error)
}

// Server holds the read of one connector slot.
type Server struct{ slot Slot }

// New returns the server over slot.
func New(slot Slot) *Server { return &Server{slot} }

// Register puts the method on server. That publishes nothing: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterSelectionServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The read is served alone.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{method: judged(reading.Read(refusal))})
}
