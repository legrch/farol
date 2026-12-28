package budget

// CPU provider and journal ports only, no native execution.

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func taskBudgetTest() *Capability { return New(time.Now, context.WithDeadline) }

type taskBudgetProviderTest struct {
	client.Provider
	support  func(context.Context) error
	dispatch func(context.Context, client.Dispatch, func(task.Reference) error) (task.Receipt, error)
}

func (p *taskBudgetProviderTest) Supports(ctx context.Context, _ task.Binding) (task.Capabilities, error) {
	if err := p.support(ctx); err != nil {
		return task.Capabilities{Create: true}, err
	}
	return task.Capabilities{Create: true}, nil
}

func (p *taskBudgetProviderTest) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress)
}

type taskBudgetObservedTest struct {
	client.Provider
	dispatch func(context.Context, client.Dispatch, func(task.Reference) error, func(context.Context, task.ExecutionEvent) error) (task.Receipt, error)
}

func (p *taskBudgetObservedTest) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress, record)
}
