package audit

import (
	"context"
	"maps"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/pkg/envelope"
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
// Attached are the methods that boot opened, each of a server of its own. The
// zero value is a connector without a log: it offers no method and ends nothing.
type Pipes struct {
	Owner             Closer
	Desktop, Attached map[string]rpc.Method
}

// Host is what the desktop's own pipe calls. It looks nothing up, so it has no
// authority.
func (p Pipes) Host() map[string]envelope.Method {
	if p.Owner == nil {
		return nil
	}
	return Methods(p.Desktop, nil)
}

// Socket is what the process of one attachment calls, under its path authority.
func (p Pipes) Socket(authorize func(context.Context, workspacect.ReadRequest) string) map[string]envelope.Method {
	if p.Owner == nil {
		return nil
	}
	return Methods(p.Attached, authorize)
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
func (p Pipes) Retired(closed error) { p.Stopped(closed == nil) }

// HostMethods gives the host its own writable method set even without a log.
func (p Pipes) HostMethods() map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	maps.Copy(methods, p.Host())
	return methods
}
