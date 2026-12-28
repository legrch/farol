package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Models answers the model port of the current source from the policy service.
type Models struct{ Policy *Service }

var _ capability.TaskSourceModelResolver = Models{}

// ResolveTaskSourceModel resolves the Codex model that a saved policy gives.
func (a Models) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	if ctx == nil || ctx.Err() != nil || a.Policy == nil {
		return capability.TaskSourceModelResolution{}, task.ErrUnavailable
	}
	resolved, err := a.Policy.Resolve(ctx, ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
	if ctx.Err() != nil || err != nil {
		return capability.TaskSourceModelResolution{}, task.ErrUnavailable
	}
	out := capability.TaskSourceModelResolution{Status: string(resolved.Status)}
	if resolved.Selection != nil {
		x := resolved.Selection
		out.Selection = &capability.TaskSourceModelSelection{Harness: x.Harness, ModelAlias: x.ModelAlias, Model: x.Model, ConfigSHA256: resolved.ConfigSHA256}
		if x.Effort != nil {
			value := *x.Effort
			out.Selection.Effort = &value
		}
	}
	return out, nil
}
