package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Process is the connector process as this process holds it: its tunnel and the
// owner of its starts. No request says anything of it.
type Process struct {
	Tunnel func() tunnel.State
	Starts interface {
		State(context.Context, StateQuery) (*StateResult, error)
	}
	// Left proves that no client of an earlier core runs.
	Left func(context.Context) error
}

var _ capability.ConnectorProcess = Process{}

// Running reports a tunnel client under way.
func (p Process) Running(context.Context) bool { return p.Tunnel().Running }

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
	state, err := p.Starts.State(ctx, StateQuery{})
	return err != nil || state.Unresolved
}
