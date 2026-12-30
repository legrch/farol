package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func (r *HistoryReader) current(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	if r.origin == nil {
		now, err := historyScope(ctx, lease)
		if err != nil || now != expected {
			return Refused
		}
		return nil
	}
	r.origin.owner.guard.Lock()
	defer r.origin.owner.guard.Unlock()
	return r.currentLocked(ctx, lease, expected)
}

// Check after any wait for the handoff gate. Lock order is handoff then reader;
// authority callbacks only copy scope and must not reenter either owner. No IO
// occurs under the reader's callback, and a gate wait never renews a stale lease.
func (r *HistoryReader) currentLocked(ctx context.Context, lease capability.HistoryReadLease, expected capability.HistoryReadScope) error {
	now, err := historyScope(ctx, lease)
	if err != nil || now != expected {
		return Refused
	}
	return r.available(ctx)
}

// Caller holds the service's dedicated guard. A later publication invalidates
// the old read origin even if an incorrectly composed authority stays active.
func (r *HistoryReader) available(ctx context.Context) error {
	s := r.origin.owner
	if err := s.check(ctx); err != nil {
		return err
	}
	if s.knownHead != r.origin.anchor.HeadDigest {
		return Refused
	}
	return nil
}
