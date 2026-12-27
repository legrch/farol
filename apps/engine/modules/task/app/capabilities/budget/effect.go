package budget

import (
	"context"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Effect bounds parent by the canonical decimal deadline, in Unix milliseconds,
// that the caller fixed before queueing the request.
func (b *Capability) Effect(parent context.Context, millis string) (context.Context, context.CancelFunc, error) {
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
func (b *Capability) Until(ctx context.Context, lease time.Time) context.Context {
	end := lease.Add(-reserve)
	if execution, ok := ctx.Value(executionKey{}).(time.Time); ok && !end.Before(execution) {
		return ctx
	}
	return context.WithValue(ctx, executionKey{}, end)
}
