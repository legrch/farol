package authority

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	app "github.com/legrch/farol/modules/computer/app/services/start"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
)

// errStopUnconfirmed answers a halt which did not end confirmed.
var errStopUnconfirmed = errors.New(string(domain.RefusedStopUnconfirmed))

// Starts is the owner of the connector's starts and stops.
type Starts interface {
	State(context.Context, app.StateQuery) (*app.StateResult, error)
	Halt(context.Context, app.HaltCommand) (*app.HaltResult, error)
	StopIdle(context.Context, app.StopIdleCommand) (*app.StopIdleResult, error)
	HoldResume(context.Context, app.HoldResumeCommand) (*app.HoldResumeResult, error)
}

// Connector is the connector as a change of the authority asks about it, over
// its owners: the tunnel owner, the one slot, the session owner and the start
// owner, which makes every stop. Each question is answered from memory, without
// a lock that a stop or a start holds.
type Connector struct {
	Tunnel  interface{ State() client.TunnelState }
	Slot    capability.StartSlot
	Session interface{ Binding() (domain.Binding, bool) }
	Starts  Starts
}

var _ capability.ExecutionConnector = Connector{}

func (c Connector) state() app.StateResult {
	state, err := c.Starts.State(context.Background(), app.StateQuery{})
	if err != nil {
		// An owner that cannot say is busy and unresolved.
		return app.StateResult{Unresolved: true, Starting: true}
	}
	return *state
}

// Running reports a tunnel that runs.
func (c Connector) Running() bool { return c.Tunnel.State().Running }

// Busy reports a task that holds the slot.
func (c Connector) Busy() bool { return c.Slot.Busy() }

// Starting reports a start under way.
func (c Connector) Starting() bool { return c.state().Starting }

// Unresolved reports an earlier effect of unknown outcome.
func (c Connector) Unresolved() bool { return c.state().Unresolved }

// Claim takes the slot.
func (c Connector) Claim() (func(), bool) { return c.Slot.Claim() }

// EndChecks takes the slot back from the checks that last between their calls.
func (c Connector) EndChecks() { c.Slot.EndChecks() }

// Binding is the open session's.
func (c Connector) Binding() (domain.Binding, bool) { return c.Session.Binding() }

// Halt asks the start owner for its halt under the original stop.
func (c Connector) Halt(ctx context.Context, halt capability.OriginalHalt) (capability.Halted, error) {
	result, err := c.Starts.Halt(ctx, app.HaltCommand{Parent: halt.Parent, Admit: halt.Admit})
	if err != nil {
		return capability.Halted{}, err
	}
	if !result.Confirmed {
		return capability.Halted{}, errStopUnconfirmed
	}
	closed := result.Closure
	return capability.Halted{Revision: result.Revision, Closure: capability.Closure{Closed: closed.Closed,
		OperationID: closed.OperationID, Digest: closed.Digest,
		BackendGeneration: closed.Binding.BackendGeneration, RuntimeID: closed.Binding.RuntimeID}}, nil
}

// HoldResume keeps Farol's own starts off until it is released.
func (c Connector) HoldResume(ctx context.Context) func(context.Context) {
	held, err := c.Starts.HoldResume(ctx, app.HoldResumeCommand{})
	if err != nil {
		return func(context.Context) {}
	}
	return held.Release
}

// StopIdle asks the start owner for the lifecycle's Stop of an idle connector.
func (c Connector) StopIdle(ctx context.Context) (bool, error) {
	result, err := c.Starts.StopIdle(ctx, app.StopIdleCommand{})
	switch {
	case err != nil:
		return true, err
	case !result.Asked:
		return false, nil
	case !result.Confirmed:
		return true, errStopUnconfirmed
	}
	return true, nil
}
