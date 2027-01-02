package operations

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Label is that of the log.
func (c *Capability) Label(ctx context.Context, set bool, workspaces []audit.Label) (current []audit.Label, saved bool, err error) {
	result, err := writing(ctx, c.calls, func(ctx context.Context, _ func() bool) (*capabilityport.LabelResult, error) {
		return c.Log.Label(ctx, capabilityport.LabelParams{
			Set:        set,
			Workspaces: workspaces,
		})
	})
	if err != nil {
		return nil, false, err
	}
	return result.Current, result.Saved, nil
}
