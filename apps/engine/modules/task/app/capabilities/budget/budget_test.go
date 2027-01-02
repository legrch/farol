package budget

// CPU provider and journal ports only, no native execution.

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func taskBudgetTest() *Capability { return New(time.Now, context.WithDeadline) }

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

func (p *taskBudgetProviderTest) DispatchObserved(ctx context.Context, d clientport.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress)
}
