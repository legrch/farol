package budget

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// Execution is the part of ctx that a provider may use. The rest stays to settle
// and to answer in. Without a budget it is all of ctx.
func (b *Capability) Execution(ctx context.Context) *capabilityport.ExecutionResult {
	bounded, cancel := ctx, context.CancelFunc(func() {})
	if deadline, ok := ctx.Value(executionKey{}).(time.Time); ok {
		bounded, cancel = b.deadlines.WithDeadline(ctx, deadline)
	}
	over := ending(ctx)
	if over == nil {
		return &capabilityport.ExecutionResult{
			Context: bounded,
			Cancel:  cancel,
		}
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
	return &capabilityport.ExecutionResult{
		Context: execution,
		Cancel: func() {
			end()
			cancel()
		},
	}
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

func (b *Capability) expired(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Timers may not yet have delivered Done at the instant of the check.
	if deadline, ok := ctx.Deadline(); ok && !deadline.After(b.now()) {
		return context.DeadlineExceeded
	}
	return nil
}
