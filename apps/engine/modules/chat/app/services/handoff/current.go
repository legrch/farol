package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (r *HistoryReader) current(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	if r.origin == nil {
		now, err := historyScope(ctx, lease)
		if err != nil || now != expected {
			return domainhandoff.Refused
		}
		return nil
	}
	return r.origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, expected) }, nil)
}

// Check after any wait for the handoff gate. Lock order is handoff then reader;
// authority callbacks only copy scope and must not reenter either owner. No IO
// occurs under the reader's callback, and a gate wait never renews a stale lease.
func (r *HistoryReader) currentLocked(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	now, err := historyScope(ctx, lease)
	if err != nil || now != expected {
		return domainhandoff.Refused
	}
	return nil
}
