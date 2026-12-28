// Package evidence is the typed inbound adapter of the support report:
// computer.support.export over the one publisher. One command carries the file
// the owner chose and what only the desktop knows; the log and the settings are
// read from their owners. It answers the file's name, size and digest, and no
// part of the report or of a path. Log and Settings are what the publisher reads
// those owners through.
package evidence

import (
	"context"

	"connectrpc.com/connect/v2"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Publisher writes one report.
type Publisher interface {
	Publish(context.Context, service.PublishCommand) (*service.PublishResult, error)
}

// Where is the server over the publisher of a launch that composed one. Any other
// launch has a nil server, under which boot publishes nothing.
func Where(composed bool, publisher func() Publisher) *Server {
	if !composed {
		return nil
	}
	held := publisher()
	if held == nil {
		return nil
	}
	return New(held)
}

// Server holds the one publisher of reports.
type Server struct{ publisher Publisher }

// New returns the server over publisher.
func New(publisher Publisher) *Server { return &Server{publisher} }

// Register puts the method on server. That publishes none: boot lists the
// procedures it opens. A nil Server registers too, for those procedures are
// bound also where no method of them is served.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterEvidenceServiceHandler(server, s)
}

// Methods is the desktop method of the opened one. claim consumes its operation
// ID before anything is read, and a repeated one writes nothing. It runs beside
// the other calls: a folder may not answer.
func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.support.export": exporting.Once(claim, codeUnknown, refusal).Beside(),
	})
}
