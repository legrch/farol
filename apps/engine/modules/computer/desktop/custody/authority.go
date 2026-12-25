package custody

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	start "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
)

// Starts is the owner of the connector's starts and stops.
type Starts interface {
	State(context.Context, start.StateQuery) (*start.StateResult, error)
}

// Process is the connector process as this process holds it: its tunnel and the
// owner of its starts. No request says anything of it.
type Process struct {
	Tunnel func() client.TunnelState
	Starts Starts
	// Left proves that no client of an earlier core runs.
	Left func(context.Context) error
}

var (
	_ capability.ConnectorProcess = Process{}
	_ capability.CheckProcess     = Process{}
)

// Running reports a tunnel client under way.
func (p Process) Running(context.Context) bool { return p.Tunnel().Running }

// Serving is Running without a client whose end was seen: the tunnel still owns
// that one, until a Stop.
func (p Process) Serving(context.Context) bool {
	held := p.Tunnel()
	return held.Running && held.Exit == nil
}

// Absent reports that this process runs no client and that none was left.
func (p Process) Absent(ctx context.Context) bool {
	return !p.Running(ctx) && !p.Unresolved(ctx) && p.Left != nil && p.Left(ctx) == nil
}

// Unresolved reports an effect of a start or a stop whose outcome is not known.
// An owner that cannot say does not know it.
func (p Process) Unresolved(ctx context.Context) bool {
	if p.Tunnel().Unresolved {
		return true
	}
	state, err := p.Starts.State(ctx, start.StateQuery{})
	return err != nil || state.Unresolved
}

// Unconfirmed is Unresolved, or a client that ended in a way nobody saw.
func (p Process) Unconfirmed(ctx context.Context) bool {
	exit := p.Tunnel().Exit
	return exit != nil && !exit.Exited || p.Unresolved(ctx)
}
