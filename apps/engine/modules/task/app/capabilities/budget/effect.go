package budget

import (
	"context"
	"strconv"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Effect bounds parent by the canonical decimal deadline, in Unix milliseconds,
// that the caller fixed before queueing the request.
func (b *Capability) Effect(parent context.Context, millis string) (*capabilityport.EffectResult, error) {
	if parent.Err() != nil {
		return nil, domain.ErrUnavailable
	}
	now := b.now()
	value, err := strconv.ParseInt(millis, 10, 64)
	if err != nil || value <= 0 || strconv.FormatInt(value, 10) != millis || value > now.UnixMilli()+29000 {
		return nil, domain.ErrInvalid
	}
	settlement := time.UnixMilli(value)
	if !settlement.After(now) {
		return nil, domain.ErrInvalid
	}
	execution := settlement.Add(-reserve)
	if !execution.After(now) {
		return nil, domain.ErrInvalid
	}
	// Preserve the original absolute budget. WithDeadline retains any earlier
	// caller ceiling without moving this metadata or restarting either budget.
	total, cancel := b.deadlines.WithDeadline(parent, settlement)
	return &capabilityport.EffectResult{
		Context: context.WithValue(total, executionKey{}, execution),
		Cancel:  cancel,
	}, nil
}
