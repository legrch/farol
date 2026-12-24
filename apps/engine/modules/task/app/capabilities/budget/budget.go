// Package budget holds the absolute deadline of one routed task effect. The
// caller's context keeps it for settlement; the selected provider gets less.
package budget

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Budget metadata only, set by the closed routed effect ingress. It carries no
// operation identity, admission, authority or provider selection. The Task
// service retains the total context for lineage/journal settlement; its existing
// selected provider receives the earlier execution context at the consumer port.
type executionKey struct{}

// endingKey holds what ends an execution before its deadline.
type endingKey struct{}

// reserve is what an effect keeps for settlement after its execution.
const reserve = 2 * time.Second

// Within derives a context bounded by an absolute deadline.
type Within func(context.Context, time.Time) (context.Context, context.CancelFunc)

// Budget takes the clock and the deadline timer from composition.
type Budget struct {
	now    func() time.Time
	within Within
}

func New(now func() time.Time, within Within) *Budget { return &Budget{now: now, within: within} }

// Effect bounds parent by the canonical decimal deadline, in Unix milliseconds,
// that the caller fixed before queueing the request.
func (b *Budget) Effect(parent context.Context, millis string) (context.Context, context.CancelFunc, error) {
	if err := parent.Err(); err != nil {
		return nil, nil, err
	}
	now := b.now()
	value, err := strconv.ParseInt(millis, 10, 64)
	if err != nil || value <= 0 || strconv.FormatInt(value, 10) != millis || value > now.UnixMilli()+29000 {
		return nil, nil, task.ErrInvalid
	}
	settlement := time.UnixMilli(value)
	if !settlement.After(now) {
		return nil, nil, task.ErrInvalid
	}
	execution := settlement.Add(-reserve)
	if !execution.After(now) {
		return nil, nil, task.ErrInvalid
	}
	// Preserve the original absolute budget. WithDeadline retains any earlier
	// caller ceiling without moving this metadata or restarting either budget.
	total, cancel := b.within(parent, settlement)
	return context.WithValue(total, executionKey{}, execution), cancel, nil
}

// Until keeps the execution of an effect inside the lease it was admitted under,
// with the same time left to settle and to answer in it. An intent stored too late
// to be sent is then a known refusal, not an unknown outcome at the end of the
// lease. It never extends the execution, and cancels nothing.
func (b *Budget) Until(ctx context.Context, lease time.Time) context.Context {
	end := lease.Add(-reserve)
	if execution, ok := ctx.Value(executionKey{}).(time.Time); ok && !end.Before(execution) {
		return ctx
	}
	return context.WithValue(ctx, executionKey{}, end)
}

// Ending ends every execution under ctx also once ended is closed. The rest of
// ctx stays, to settle and to answer in. A nil one never ends any.
func Ending(ctx context.Context, ended <-chan struct{}) context.Context {
	if ended == nil {
		return ctx
	}
	return context.WithValue(ctx, endingKey{}, ended)
}

func ending(ctx context.Context) <-chan struct{} {
	ended, _ := ctx.Value(endingKey{}).(<-chan struct{})
	return ended
}

// ended says that Ending ended the executions under ctx.
func ended(ctx context.Context) bool {
	select {
	case <-ending(ctx):
		return true
	default:
		return false
	}
}

type provider struct {
	client.Provider
	budget *Budget
}
type observedProvider struct {
	*provider
	observed client.ObservedProvider
}

// Provider runs the selected provider's qualification and dispatch inside the
// execution deadline, without adding or dropping observed dispatch support.
func (b *Budget) Provider(selected client.Provider) client.Provider {
	bounded := &provider{selected, b}
	if observed, ok := selected.(client.ObservedProvider); ok {
		return &observedProvider{bounded, observed}
	}
	return bounded
}

// Execution is the part of ctx that a provider may use. The rest stays to settle
// and to answer in. Without a budget it is all of ctx.
func (b *Budget) Execution(ctx context.Context) (context.Context, context.CancelFunc) {
	bounded, cancel := ctx, context.CancelFunc(func() {})
	if deadline, ok := ctx.Value(executionKey{}).(time.Time); ok {
		bounded, cancel = b.within(ctx, deadline)
	}
	over := ending(ctx)
	if over == nil {
		return bounded, cancel
	}
	execution, end := context.WithCancel(bounded)
	if ended(ctx) {
		end() // Nothing begins in it any more.
	} else {
		go func() {
			select {
			case <-over:
				end()
			case <-execution.Done():
			}
		}()
	}
	return execution, func() { end(); cancel() }
}

func (b *Budget) expired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Timers may not yet have delivered Done at the instant of the check.
	if deadline, ok := ctx.Deadline(); ok && !deadline.After(b.now()) {
		return context.DeadlineExceeded
	}
	return nil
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

func (b *Budget) beforeDispatch(ctx, execution context.Context) (task.Receipt, error) {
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
