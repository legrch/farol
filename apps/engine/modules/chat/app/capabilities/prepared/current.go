package prepared

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Current writes nothing.
func (c *Capability) Current(ctx context.Context, kind operation.Kind, workspace, id, shown string, facts task.Facts) (refusal string, verdict task.Verdict, err error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return "", task.Verdict{}, err
	}
	defer unlock()
	if refused := c.admit(kind, workspace, shown, facts); refused != nil {
		var own *failure.Error
		if !errors.As(refused, &own) {
			return "", task.Verdict{}, refused
		}
		refusal = own.Code()
	}
	if id != "" {
		verdict = c.verdict(ctx, kind, id, facts)
	}
	return refusal, verdict, nil
}
