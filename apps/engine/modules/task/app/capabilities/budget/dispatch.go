package budget

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (b *Capability) beforeDispatch(ctx, execution context.Context) (task.Receipt, error) {
	// Parent cancellation is not proof that an earlier effect was refused.
	if err := b.expired(ctx); err != nil {
		return task.Receipt{}, err
	}
	if ended(ctx) {
		return task.Receipt{State: task.Rejected, Code: task.NotSent}, nil
	}
	if err := b.expired(execution); err != nil {
		if _, budgeted := ctx.Value(executionKey{}).(time.Time); budgeted && errors.Is(err, context.DeadlineExceeded) {
			// Only this dispatch has not begun. Settle its original admitted
			// intent using the outer context; do not cancel or retry a provider.
			return task.Receipt{State: task.Rejected, Code: "TASK_REQUEST_DEADLINE_EXPIRED"}, nil
		}
		return task.Receipt{}, err
	}
	return task.Receipt{}, nil
}

func (p *provider) Dispatch(ctx context.Context, dispatch client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	if receipt, err := p.budget.beforeDispatch(ctx, execution); err != nil || receipt.State == task.Rejected {
		return receipt, err
	}
	return p.Provider.Dispatch(execution, dispatch, progress)
}

func (p *observedProvider) DispatchObserved(ctx context.Context, dispatch client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	if receipt, err := p.budget.beforeDispatch(ctx, execution); err != nil || receipt.State == task.Rejected {
		return receipt, err
	}
	// Keep the original callback owners and retained observation lifetime. This
	// wrapper shortens the selected execution, never replaces its event sink.
	return p.observed.DispatchObserved(execution, dispatch, progress, record)
}
