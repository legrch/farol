package audit

import (
	"context"
	"maps"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Closer ends the log with its backend.
type Closer interface {
	// Close ends the background work and joins the calls'.
	Close()
	// Stopped records how the core's stop ended, after the other owners closed.
	Stopped(confirmed bool)
}

// Pipes is the one log on both kinds of pipe, for the connector, which has the
// desktop's and those of the processes attached to its slots. Desktop and
// Attached are the opened methods, each of a server of its own. The zero value is
// a connector without a log: it offers no method and ends nothing.
type Pipes struct {
	Owner    Closer
	Desktop  map[string]rpc.Method
	Attached map[string]rpc.Method
}

// Open serves log to both kinds of pipe. Each kind has a server of its own, for
// the same methods mean another thing there.
func Open(log interface {
	Log
	Closer
}) (Pipes, error) {
	desktop, err := open(New(log, true),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceSnapshotProcedure,
		computerv1connect.AuditServiceNoticeProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	if err != nil {
		return Pipes{}, err
	}
	attached, err := open(New(log, false),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceLookupProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	return Pipes{
		Owner:    log,
		Desktop:  desktop,
		Attached: attached,
	}, err
}

func open(served *Server, procedures ...string) (map[string]rpc.Method, error) {
	server := connect.NewServer()
	served.Register(server)
	return rpc.Bind(server, invocation.Name, procedures...)
}

// Host is what the desktop's own pipe calls. It looks nothing up, so it has no
// authority.
func (p Pipes) Host() map[string]envelope.Method {
	if p.Owner == nil {
		return nil
	}
	return methods(p.Desktop, peer{})
}

// SocketFor is what the process of one attachment calls, under its path authority.
func (p Pipes) SocketFor(c identity.Client, authorize func(context.Context, *computerv1.ReadRequest) string) map[string]envelope.Method {
	if p.Owner == nil {
		return nil
	}
	return methods(p.Attached, peer{
		client:    c,
		authorize: authorize,
	})
}

// Close ends the background work of the log and joins the calls'.
func (p Pipes) Close() {
	if p.Owner != nil {
		p.Owner.Close()
	}
}

// Stopped records how the core's stop ended.
func (p Pipes) Stopped(confirmed bool) {
	if p.Owner != nil {
		p.Owner.Stopped(confirmed)
	}
}

// Retired confirms the stop only when every owner released successfully.
func (p Pipes) Retired(closed error) {
	p.Stopped(closed == nil)
}

// HostMethods gives the host its own writable method set even without a log.
func (p Pipes) HostMethods() map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	maps.Copy(methods, p.Host())
	return methods
}
