package policy

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

// Effective is the Codex model that is in force. A saved policy decides as
// ResolveTaskSourceModel does, and one that does not resolve refuses. Only where
// none is saved does the runtime's default model decide.
func (c *Capability) Effective(ctx context.Context, input capabilityport.EffectiveParams) (source.Selection, error) {
	config, models := input.Config, input.Models

	saved, err := c.ResolveTaskSourceModel(ctx, config)
	if err != nil {
		return source.Selection{}, err
	}
	switch {
	case policy.Status(saved.Status) == policy.Ready && saved.Selection != nil:
		return *saved.Selection, nil
	case policy.Status(saved.Status) != policy.ConfigMissing:
		return source.Selection{}, domain.ErrAgentModel
	}
	return policy.Default(models)
}
