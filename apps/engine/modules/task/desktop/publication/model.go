package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Consumer-owned port mapping; neither application service imports its sibling.
type models struct{ policy *modelapp.Service }

// Models answers the current source owner's model port from the policy owner.
func Models(policy *modelapp.Service) capability.TaskSourceModelResolver { return models{policy} }

func (a models) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	if ctx == nil || ctx.Err() != nil || a.policy == nil {
		return capability.TaskSourceModelResolution{}, task.ErrUnavailable
	}
	resolved, err := a.policy.Resolve(ctx, modelapp.ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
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
