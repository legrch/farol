package budget

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type provider struct {
	client.Provider
	budget *Capability
}

// Provider runs the selected provider's qualification and dispatch inside the
// execution deadline.
func (b *Capability) Provider(selected client.Provider) client.Provider {
	return &provider{selected, b}
}

func (p *provider) Supports(ctx context.Context, binding task.Binding) (task.Capabilities, error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	if err := p.budget.expired(execution); err != nil {
		return task.Capabilities{}, err
	}
	capabilities, err := p.Provider.Supports(execution, binding)
	if err != nil {
		return capabilities, err
	}
	// A provider may return success after waiting past its context deadline.
	// That evidence cannot authorize a new admission after execution expired.
	if err := p.budget.expired(execution); err != nil {
		return task.Capabilities{}, err
	}
	return capabilities, nil
}
