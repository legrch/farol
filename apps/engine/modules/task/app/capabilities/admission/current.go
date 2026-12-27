package admission

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) WithCurrent(ctx context.Context, inspect func(*task.CurrentBinding) error) error {
	if c == nil || c.owner == nil || inspect == nil {
		return task.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	calls := 0
	var inspected error
	err := c.owner.WithCurrent(ctx, func(current *task.CurrentBinding) (callbackErr error) {
		defer func() { inspected = callbackErr }()
		calls++
		if calls != 1 {
			return task.ErrUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if current == nil {
			return inspect(nil)
		}
		if *current != c.selected {
			return task.ErrIdentity
		}
		copy := *current
		return inspect(&copy)
	})
	if err != nil {
		// Preserve the consumer callback's classified refusal unchanged; owner
		// failures cannot disclose native/persistence diagnostics through here.
		if inspected != nil && errors.Is(err, inspected) {
			return inspected
		}
		return task.ErrUnavailable
	}
	if calls != 1 {
		return task.ErrUnavailable
	}
	return inspected
}
