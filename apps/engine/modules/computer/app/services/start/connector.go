package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// errStopUnconfirmed answers a halt which did not end confirmed.
var errStopUnconfirmed = errors.New(string(connector.RefusedStopUnconfirmed))

// Starts is the owner of the connector's starts and stops as Connector asks it. The
// owner of the authority is composed before it, so it may come later.
type Starts interface {
	State(context.Context, StateQuery) (*StateResult, error)
	forHalt(func(context.Context) bool) halter
	StopIdle(context.Context, StopIdleCommand) (*StopIdleResult, error)
}

type halter interface {
	Halt(context.Context, HaltCommand) (*HaltResult, error)
}

// Connector is the connector as a change of the authority asks about it, over
// its owners: the tunnel owner, the one slot, the session owner and the start
// owner, which makes every stop. Each question is answered from memory, without
// a lock that a stop or a start holds.
type Connector struct {
	Tunnel  interface{ State() tunnel.State }
	Slot    capability.StartSlot
	Session interface {
		Binding() (wire.Binding, bool)
	}
	Starts Starts
	// Ended hears that a stop was confirmed, and whether it ended a live connector:
	// one with an open session, also where its client had died.
	Ended func(live bool)
}

var (
	_ capability.ExecutionConnector = Connector{}
	_ Starts                        = (*Service)(nil)
)

func (c Connector) state() StateResult {
	state, err := c.Starts.State(context.Background(), StateQuery{})
	if err != nil {
		// An owner that cannot say is busy and unresolved.
		return StateResult{Unresolved: true, Starting: true}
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
func (c Connector) Binding() (wire.Binding, bool) { return c.Session.Binding() }

// Halt asks the start owner for its halt under the original stop.
func (c Connector) Halt(ctx context.Context, halt capability.OriginalHalt) (capability.Halted, error) {
	result, err := c.Starts.forHalt(halt.Admit).Halt(ctx, HaltCommand{Parent: halt.Parent})
	if err != nil {
		return capability.Halted{}, err
	}
	if !result.Confirmed {
		return capability.Halted{}, errStopUnconfirmed
	}
	closed := result.Closure
	c.Ended(closed.Closed)
	return capability.Halted{Revision: result.Revision, Closure: capability.Closure{Closed: closed.Closed,
		OperationID: closed.OperationID, Digest: closed.Digest,
		BackendGeneration: closed.Binding.BackendGeneration, RuntimeID: closed.Binding.RuntimeID}}, nil
}

// StopIdle asks the start owner for the lifecycle's Stop of an idle connector.
func (c Connector) StopIdle(ctx context.Context) (bool, error) {
	// No tunnel runs, so an open session is that of a client that died.
	_, open := c.Session.Binding()
	result, err := c.Starts.StopIdle(ctx, StopIdleCommand{})
	switch {
	case err != nil:
		return true, err
	case !result.Asked:
		return false, nil
	case !result.Confirmed:
		return true, errStopUnconfirmed
	}
	c.Ended(open)
	return true, nil
}
