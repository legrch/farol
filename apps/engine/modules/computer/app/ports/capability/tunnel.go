package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

type UseResult struct {
	Tunnel clientport.Tunnel
	Code   string
}

// TunnelOwner is the owner of the one tunnel client as the desktop's use cases
// ask it.
type TunnelOwner interface {
	// Fits is the code that refuses host, empty for the host of the owner there
	// is and for any host before there is one. It builds nothing.
	Fits(tunnel.Host) string
	// Use answers the owner of this host, and builds it for the first one.
	Use(tunnel.Host) *UseResult
	// Judged is who judges what the desktop asks, nil for nobody.
	Judged() TunnelJudge
	// Shut reports that the owner is being closed: no work is taken any more.
	Shut() bool
	// Health is nil without an owner and as the owner answers otherwise.
	Health(context.Context) *tunnel.Health
	// Polling is nil without an owner and as the owner answers otherwise.
	Polling(context.Context) *tunnel.Polling
	Snapshot() tunnel.Snapshot
	// Listen names who takes the reports of the owner that is built later.
	Listen(func(tunnel.Report))
	// Shutdown takes no more work and ends the client. stop ends the calls that
	// wait for it, between the two.
	Shutdown(stop func()) error
}
