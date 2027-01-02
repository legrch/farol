package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Acknowledge ends an operation. It takes no lease.
func (c *Capability) Acknowledge(ctx context.Context, id string) (operation.Record, error) {
	var observed operation.Record
	current, found, err := c.delivery(ctx, id)
	if err != nil {
		return operation.Record{}, err
	}
	if found && current.Phase == operation.Retained && current.HasResult {
		observed = current
		if err := c.observe(ctx, observed); err != nil {
			return operation.Record{}, err
		}
	}
	record, _, err := c.apply(ctx, id, change{
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			// A reset or replacement may have run while Computer answered.
			if found && held.Phase == operation.Retained && held.ID == id && durable(held) != durable(observed) {
				return operation.Record{}, false, domain.ErrOperationConflict
			}
			return operation.Acknowledge(held, found, id, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}

// delivery checks the same admission as apply before asking for a settings change.
func (c *Capability) delivery(ctx context.Context, id string) (held operation.Record, found bool, err error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return operation.Record{}, false, ErrUnavailable
	}
	if !operation.Identifier(id) {
		return operation.Record{}, false, domain.ErrOperationValue
	}
	if !c.shared.writable {
		return operation.Record{}, false, ErrUnavailable
	}
	stored, err := c.parts.Records.FindOperation(ctx)
	if err != nil {
		return operation.Record{}, false, unread(err)
	}
	if stored == nil {
		return operation.Record{}, false, nil
	}
	if stored.ID != id {
		return operation.Record{}, false, domain.ErrOperationNotFound
	}
	return *stored, true, nil
}
