// Package budget holds the absolute deadline of one routed task effect. The
// caller's context keeps it for settlement; the selected provider gets less.
package budget

import (
	"context"
	"time"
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

// Capability takes the clock and the deadline timer from composition.
type Capability struct {
	now    func() time.Time
	within Within
}

func New(now func() time.Time, within Within) *Capability {
	return &Capability{
		now:    now,
		within: within,
	}
}
