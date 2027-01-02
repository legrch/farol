package profile

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Dispatch(ctx context.Context, input capabilityport.DispatchParams) (task.Receipt, error) {
	in, effect := input.Scope, input.Effect

	if err := c.seal(ctx, &in); err != nil {
		return task.Receipt{}, err
	}
	if !in.Grant.Control {
		return task.Receipt{}, domain.ErrUnsupported
	}
	if effect.OperationID == "" || effect.TaskID != in.Turn.TaskID {
		return task.Receipt{}, domain.ErrInvalid
	}
	ctx = context.WithoutCancel(ctx)
	if effect.Action == task.Continue {
		in.Turn.TaskEpoch = c.epoch(in.Turn)
	}
	record, fresh, err := c.enter(in, effect.OperationID)
	if err != nil {
		return task.Receipt{}, err
	}
	receipt, reused, err := c.effect(ctx, in, record, effect)
	receipt, kept, err := c.outcome(ctx, effect.OperationID, receipt, err)
	if effect.Action == task.Cancel && reused && kept == task.Nothing {
		// The client of the running turn may be the reason, and a turn must be
		// stoppable without it. Nothing is stored, so nothing is sent twice.
		c.drop(ctx, record)
		receipt, _, err = c.effect(ctx, in, record, effect)
		receipt, kept, err = c.outcome(ctx, effect.OperationID, receipt, err)
	}
	// Only a client whose effect was settled is used again: why another one never
	// began is not known, and one that lost an answer, or was not let send, takes
	// no further effect. Nor does one that refused a stop: what it holds may be the
	// reason, and the next press must not meet it again.
	if kept != task.Settled || receipt.Code == task.NotSent || effect.Action == task.Cancel && receipt.State == task.Rejected {
		c.drop(ctx, record)
	}
	c.leave(record, in.Turn, kept == task.Nothing && (effect.Action == task.Create || effect.Action == task.Continue), fresh && effect.Action == task.Create)
	return receipt, err
}
