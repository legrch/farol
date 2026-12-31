// Package audit is the typed inbound adapter of the operations log:
// operation.log.append, labels, snapshot, interrupted, flush and lookup. The
// desktop's own pipe and the process attached to a connector slot are each served
// by a server of their own. The log's capability bounds every call.
package audit

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Log is the operations log in the lifetime of one backend.
type Log interface {
	Append(ctx context.Context, writer string, items []audit.Item, counters []byte) (entries []string, saved bool, err error)
	Label(ctx context.Context, set bool, workspaces []audit.Label) (current []audit.Label, saved bool, err error)
	Snapshot(ctx context.Context, writer, known, cursor string) (*audit.Page, error)
	Notice(context.Context) (recorded bool, err error)
	Flush(ctx context.Context, writer string, counters []byte) (saved bool, err error)
	Drain(ctx context.Context, writer string, counters []byte) (saved, drained bool, err error)
	Lookup(ctx context.Context, query audit.LookupQuery, authorize func(context.Context) string) (status, stage, reason string, err error)
}

var _ Log = (*operations.Capability)(nil)

// Server serves the log to one kind of peer.
type Server struct {
	log Log
	// desktop marks the peer that owns the core. Only it tells the workspace
	// names, and only its closing flush drains the log.
	desktop bool
}

// New returns the server over log, for the desktop or for an attached process.
func New(log Log, desktop bool) *Server { return &Server{log: log, desktop: desktop} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterAuditServiceHandler(server, s)
}

// Methods are the methods of the opened ones. authorize is the peer's current
// path authority over one read, under which a lookup runs; without it nothing is
// found. They run beside each other: the log orders them itself, and none waits
// behind other work.
func Methods(opened map[string]rpc.Method, authorize func(context.Context, workspacect.ReadRequest) string) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"operation.log.append":      outliving(appending.Read(refusal)),
		"operation.log.labels":      outliving(labelling.Read(refusal)),
		"operation.log.interrupted": outliving(noticing.Read(refusal)),
		"operation.log.flush":       outliving(flushing.Read(refusal)),
		"operation.log.snapshot":    paging.Read(refusal).Beside(),
		"operation.log.lookup":      under(authorize, looking.Read(refusal)).Beside(),
	})
}

// outliving serves a method that writes the log. It is begun and it goes on
// whatever became of its caller, whose context is then invocation.Connection.
func outliving(served invocation.Served) invocation.Served {
	begun := invocation.Served(func(method rpc.Method) envelope.Method {
		detached := served(method)
		handle := detached.Handle
		detached.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithoutCancel(ctx), request)
		}
		return detached
	})
	return begun.Connected().Beside()
}
