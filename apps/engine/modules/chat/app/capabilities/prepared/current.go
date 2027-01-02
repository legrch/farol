package prepared

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Current writes nothing.
func (c *Capability) Current(ctx context.Context, params capabilityport.CurrentParams) (*capabilityport.CurrentResult, error) {
	var refusal string
	var verdict task.Verdict

	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if refused := c.admit(params.Kind, params.Workspace, params.Shown, params.Facts); refused != nil {
		var own *failure.Error
		if !errors.As(refused, &own) {
			return nil, refused
		}
		refusal = own.Code()
	}
	if params.ID != "" {
		verdict = c.verdict(ctx, params.Kind, params.ID, params.Facts)
	}
	return &capabilityport.CurrentResult{
		Refusal: refusal,
		Verdict: verdict,
	}, nil
}
