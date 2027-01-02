package budget

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// What ends the execution early leaves the rest of the call to settle in. A
// dispatch that has not begun by then is not made.
func TestAnEndedExecutionLeavesTheCallToSettleIn(t *testing.T) {
	began, calls := make(chan struct{}), 0
	provider := &taskBudgetProviderTest{
		support: func(context.Context) error { return nil },
		dispatch: func(execution context.Context, _ clientport.Dispatch, _ func(task.Reference) error) (task.Receipt, error) {
			calls++
			close(began)
			<-execution.Done()
			return task.Receipt{}, execution.Err()
		},
	}
	wrapped := taskBudgetTest().Provider(provider)
	ended := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ctx = Ending(taskBudgetTest().Until(ctx, time.Now().Add(time.Minute)), ended)
	go func() {
		<-began
		close(ended)
	}()
	if receipt, err := wrapped.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	}); !errors.Is(err, context.Canceled) || receipt.State == task.Rejected || ctx.Err() != nil {
		t.Fatal("a dispatch under way: ", receipt, err, ctx.Err())
	}
	if receipt, err := wrapped.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	}); err != nil || receipt != (task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}) || calls != 1 {
		t.Fatal("a dispatch after the end: ", receipt, err, calls)
	}
	over := make(chan struct{})
	close(over)
	if _, err := taskBudgetTest().Provider(provider).Supports(Ending(context.Background(), over), task.Binding{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a qualification after the end: ", err)
	}
}
