package budget

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// What ends the execution early leaves the rest of the call to settle in. A
// dispatch that has not begun by then is not made.
func TestAnEndedExecutionLeavesTheCallToSettleIn(t *testing.T) {
	began, calls := make(chan struct{}), 0
	provider := &taskBudgetProviderTest{support: func(context.Context) error { return nil }, dispatch: func(execution context.Context, _ client.Dispatch, _ func(task.Reference) error) (task.Receipt, error) {
		calls++
		close(began)
		<-execution.Done()
		return task.Receipt{}, execution.Err()
	}}
	observed := &taskBudgetObservedTest{Provider: provider, dispatch: func(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
		return provider.dispatch(ctx, d, progress)
	}}
	for _, selected := range []client.Provider{provider, observed} {
		began, calls = make(chan struct{}), 0
		wrapped := taskBudgetTest().Provider(selected)
		call := func(ctx context.Context) (task.Receipt, error) {
			if p, ok := wrapped.(client.ObservedProvider); ok {
				return p.DispatchObserved(ctx, client.Dispatch{}, nil, nil)
			}
			return wrapped.Dispatch(ctx, client.Dispatch{}, nil)
		}
		over := make(chan struct{})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		ctx = Ending(taskBudgetTest().Until(ctx, time.Now().Add(time.Minute)), over)
		go func() {
			<-began
			close(over)
		}()
		if receipt, err := call(ctx); !errors.Is(err, context.Canceled) || receipt.State == task.Rejected || ctx.Err() != nil {
			t.Fatal("a dispatch under way: ", receipt, err, ctx.Err())
		}
		if receipt, err := call(ctx); err != nil || receipt != (task.Receipt{State: task.Rejected, Code: task.NotSent}) || calls != 1 {
			t.Fatal("a dispatch after the end: ", receipt, err, calls)
		}
	}
	over := make(chan struct{})
	close(over)
	if _, err := taskBudgetTest().Provider(provider).Supports(Ending(context.Background(), over), task.Binding{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a qualification after the end: ", err)
	}
}
