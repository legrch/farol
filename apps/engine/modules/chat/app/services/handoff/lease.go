package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func (r *HistoryReader) admit(ctx context.Context) (capability.HistoryReadLease, capability.HistoryReadScope, error) {
	if r == nil || ctx == nil || ctx.Err() != nil {
		return nil, capability.HistoryReadScope{}, Invalid
	}
	lease, err := r.deps.Authority.AdmitHistoryRead(ctx)
	if err != nil {
		return nil, capability.HistoryReadScope{}, err
	}
	scope, err := historyScope(ctx, lease)
	if err != nil || scope.ProfileID != r.scope.ProfileID || scope.BackendGeneration != r.scope.BackendGeneration {
		return nil, capability.HistoryReadScope{}, Refused
	}
	return lease, scope, nil
}

func historyScope(ctx context.Context, lease capability.HistoryReadLease) (capability.HistoryReadScope, error) {
	var scope capability.HistoryReadScope
	if ctx == nil || lease == nil {
		return scope, Invalid
	}
	calls := 0
	err := lease.WithCurrent(ctx, func(current capability.HistoryReadScope) error {
		calls++
		if calls != 1 || !opaque.Valid(current.ProfileID) || !opaque.Valid(current.BackendGeneration) || !opaque.Valid(current.OwnerID) {
			return Refused
		}
		scope = current
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return capability.HistoryReadScope{}, Refused
	}
	return scope, nil
}
