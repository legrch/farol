package budget

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

type taskBudgetReadTest struct {
	clientport.Provider
	want context.Context
	t    *testing.T
}

func (p *taskBudgetReadTest) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	ref := input.At

	if ctx != p.want {
		p.t.Fatal("observation context was replaced")
	}
	return clientport.Observation{
		Reference: ref,
		Lifecycle: task.Running,
	}, nil
}

func TestTaskRequestBudgetPreservesObservationAndActualReceipt(t *testing.T) {
	readCtx := context.Background()
	plain := &taskBudgetReadTest{
		want: readCtx,
		t:    t,
	}
	ref := task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-1",
	}
	executionDeadline := time.Now().Add(30 * time.Millisecond)
	total, cancel := context.WithDeadline(context.Background(), executionDeadline.Add(2*time.Second))
	defer cancel()
	ctx := context.WithValue(total, executionKey{}, executionDeadline)
	providerErr := errors.New("original lost acknowledgement")
	actual := task.Receipt{
		State:     task.Uncertain,
		Reference: ref,
		Code:      "ORIGINAL_UNKNOWN",
	}
	callbackCtx := context.WithValue(context.Background(), executionKey{}, "provider observation lifetime")
	progressCalls, eventCalls, dispatchCalls := 0, 0, 0
	selected := &taskBudgetObservedTest{
		Provider: plain,
		dispatch: func(execution context.Context, d clientport.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
			dispatchCalls++
			deadline, _ := execution.Deadline()
			if !deadline.Equal(executionDeadline) || d.Intent.OperationID != "create-1" {
				t.Fatal("original dispatch budget or identity changed")
			}
			if err := progress(ref); err != nil {
				t.Fatal(err)
			}
			if err := record(callbackCtx, task.ExecutionEvent{}); err != nil {
				t.Fatal(err)
			}
			<-execution.Done()
			return actual, providerErr
		},
	}
	wrapped := taskBudgetTest().Provider(selected)
	receipt, err := wrapped.DispatchObserved(ctx, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{Intent: task.Intent{OperationID: "create-1"}},
		Progress: func(got task.Reference) error {
			progressCalls++
			if got != ref {
				t.Fatal("original lineage changed")
			}
			return nil
		},
		Record: func(got context.Context, _ task.ExecutionEvent) error {
			eventCalls++
			if got != callbackCtx {
				t.Fatal("retained observation lifetime replaced")
			}
			return nil
		},
	})
	if receipt != actual || err != providerErr || dispatchCalls != 1 || progressCalls != 1 || eventCalls != 1 || ctx.Err() != nil {
		t.Fatal("possible effect reclassified or callbacks/settlement lost", receipt, err)
	}
	observation, err := wrapped.Observe(readCtx, clientport.ObserveParams{
		Binding: task.Binding{},
		At:      ref,
	})
	if err != nil || observation.Reference != ref {
		t.Fatal(observation, err)
	}
}

func TestProviderRefusesQualificationEvidenceAfterExecutionExpired(t *testing.T) {
	now := time.Now()
	ctx := context.WithValue(context.Background(), executionKey{}, now.Add(time.Hour))
	clock := now
	budget := New(func() time.Time { return clock }, systemclock.System{})
	qualified := 0
	wrapped := budget.Provider(&taskBudgetProviderTest{support: func(context.Context) error {
		qualified++
		clock = now.Add(2 * time.Hour)
		return nil
	}})
	for _, calls := range []int{1, 1} {
		capabilities, err := wrapped.Supports(ctx, task.Binding{})
		if !errors.Is(err, context.DeadlineExceeded) || capabilities != (task.Capabilities{}) || qualified != calls {
			t.Fatal("expired execution qualified", capabilities, err, qualified)
		}
	}
	providerErr := errors.New("qualification unavailable")
	clock = now
	wrapped = budget.Provider(&taskBudgetProviderTest{support: func(context.Context) error { return providerErr }})
	if capabilities, err := wrapped.Supports(ctx, task.Binding{}); err != providerErr || !capabilities.Create {
		t.Fatal("provider refusal replaced", capabilities, err)
	}
}

type taskBudgetObservedTest struct {
	clientport.Provider
	dispatch func(context.Context, clientport.Dispatch, func(task.Reference) error, func(context.Context, task.ExecutionEvent) error) (task.Receipt, error)
}

func (p *taskBudgetObservedTest) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, record := input.Dispatch, input.Progress, input.Record

	return p.dispatch(ctx, d, progress, record)
}
