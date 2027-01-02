package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Recover opens the shared journal for changes, once. It sends nothing: a
// preview is discarded and an intent without a result is retained as unknown. A
// fresh start delivers nothing and only discards a preview: over a record that is
// not settled it changes nothing and takes no change. A recovery that fails
// leaves the journal closed.
func (c *Capability) Recover(ctx context.Context, params capabilityport.RecoverLedgerParams) (*capabilityport.LedgerRecovery, error) {
	result, err := c.openShared(ctx, params.Fresh, params.Partition)
	if err != nil || !result.Outstanding || !result.Record.HasResult {
		return result, err
	}
	// Delivery remains available even when Setup could not be updated.
	if save := c.observe(ctx, result.Record); save != nil {
		result.ObservationUnknown = failure.Of(save) == failure.Unknown
	}
	// The owner could dismiss the task while Computer held its writer turn.
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	current, err := c.parts.Records.FindOperation(ctx)
	if err != nil {
		c.shared.writable = false
		return nil, errUnconfirmed
	}
	if current == nil || durable(*current) != durable(result.Record) {
		result.Outstanding = false
		result.Record = operation.Record{}
	}
	return result, nil
}

func (c *Capability) openShared(ctx context.Context, fresh bool, partition string) (*capabilityport.LedgerRecovery, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if ctx.Err() != nil || c.shared.ran {
		return nil, ErrUnavailable
	}
	c.shared.ran = true
	c.partition = partition
	if fresh {
		settled, err := c.reopened(ctx)
		if err != nil {
			return nil, err
		}
		c.shared.writable = settled
		return &capabilityport.LedgerRecovery{}, nil
	}
	record, outstanding, err := c.restarted(ctx)
	if err != nil {
		return nil, err
	}
	c.shared.writable = true
	result := &capabilityport.LedgerRecovery{Outstanding: outstanding}
	if outstanding {
		result.Record = record
	}
	return result, nil
}

// reopened makes of the shared journal what a start that keeps its history
// makes of it, and answers whether it takes changes. The gate is held.
func (c *Capability) reopened(ctx context.Context) (settled bool, err error) {
	_, _, err = c.step(ctx, change{
		preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, free := operation.Reopen(held, found, at)
			settled = free
			return next, write, nil
		},
	})
	return settled, err
}

// restarted makes of the journal what a restart makes of it. The gate is held.
func (c *Capability) restarted(ctx context.Context) (record operation.Record, outstanding bool, err error) {
	record, _, err = c.step(ctx, change{
		preview: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			next, write, waiting := operation.Recover(held, found, at)
			outstanding = waiting
			return next, write, nil
		},
	})
	return record, outstanding, err
}
