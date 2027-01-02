package budget

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Provider runs the selected provider's qualification and dispatch inside the
// execution deadline.
func (b *Capability) Provider(selected clientport.Provider) clientport.Provider {
	return &p{selected, b}
}

type p struct {
	clientport.Provider
	budget *Capability
}

func (p *p) Supports(ctx context.Context, binding task.Binding) (task.Capabilities, error) {
	window := p.budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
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
