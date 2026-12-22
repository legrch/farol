package publication

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Consumer-owned port mapping; neither application service imports its sibling.
type models struct{ policy *modelapp.Service }

// Models answers the current source owner's model port from the policy owner.
func Models(policy *modelapp.Service) port.TaskSourceModelResolver { return models{policy} }

func (a models) ResolveTaskSourceModel(ctx context.Context, raw []byte) (port.TaskSourceModelResolution, error) {
	if ctx == nil || ctx.Err() != nil || a.policy == nil {
		return port.TaskSourceModelResolution{}, task.ErrUnavailable
	}
	resolved, err := a.policy.Resolve(ctx, modelapp.ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
	if ctx.Err() != nil || err != nil {
		return port.TaskSourceModelResolution{}, task.ErrUnavailable
	}
	out := port.TaskSourceModelResolution{Status: string(resolved.Status)}
	if resolved.Selection != nil {
		x := resolved.Selection
		out.Selection = &port.TaskSourceModelSelection{Harness: x.Harness, ModelAlias: x.ModelAlias, Model: x.Model, ConfigSHA256: resolved.ConfigSHA256}
		if x.Effort != nil {
			value := *x.Effort
			out.Selection.Effort = &value
		}
	}
	return out, nil
}
