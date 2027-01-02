// Package budget holds the absolute deadline of one routed task effect. The
// caller's context keeps it for settlement; the selected provider gets less.
package budget

import (
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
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

// Capability takes the clock and the deadline timer from composition.
type Capability struct {
	now       func() time.Time
	deadlines clock.Deadlines
}

func New(now func() time.Time, deadlines clock.Deadlines) *Capability {
	return &Capability{
		now:       now,
		deadlines: deadlines,
	}
}
