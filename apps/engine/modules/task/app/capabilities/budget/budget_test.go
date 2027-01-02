package budget

// CPU provider and journal ports only, no native execution.

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func taskBudgetTest() *Capability { return New(time.Now, systemclock.System{}) }

type taskBudgetProviderTest struct {
	clientport.Provider
	support  func(context.Context) error
	dispatch func(context.Context, clientport.Dispatch, func(task.Reference) error) (task.Receipt, error)
}

func (p *taskBudgetProviderTest) Supports(ctx context.Context, _ task.Binding) (task.Capabilities, error) {
	if err := p.support(ctx); err != nil {
		return task.Capabilities{Create: true}, err
	}
	return task.Capabilities{Create: true}, nil
}

func (p *taskBudgetProviderTest) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress := input.Dispatch, input.Progress

	return p.dispatch(ctx, d, progress)
}
