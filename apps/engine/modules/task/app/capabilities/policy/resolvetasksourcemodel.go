package policy

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

// ResolveTaskSourceModel resolves the Codex model that a saved policy gives.
func (c *Capability) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capabilityport.TaskSourceModelResolution, error) {
	if ctx == nil || ctx.Err() != nil || c == nil {
		return capabilityport.TaskSourceModelResolution{}, domain.ErrUnavailable
	}
	resolved, err := c.Resolve(ctx, capabilityport.ResolveParams{
		Config:    raw,
		Selection: []byte(`{"harness":"codex"}`),
	})
	if ctx.Err() != nil || err != nil {
		return capabilityport.TaskSourceModelResolution{}, domain.ErrUnavailable
	}
	out := capabilityport.TaskSourceModelResolution{Status: string(resolved.Status)}
	if resolved.Selection != nil {
		x := resolved.Selection
		out.Selection = &source.Selection{
			Harness:      x.Harness,
			ModelAlias:   x.ModelAlias,
			Model:        x.Model,
			Effort:       x.Effort,
			ConfigSHA256: resolved.ConfigSHA256,
		}
	}
	return out, nil
}
