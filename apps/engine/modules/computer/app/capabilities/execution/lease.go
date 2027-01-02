package execution

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// granted fixes one binding and one deadline. Every phase of the operation
// checks this same grant against the current owners.
type granted struct {
	issuer  *Capability
	binding authority.Binding
	fixed   authority.ExecutionLease
}

var _ repoport.AccessRepository = (*granted)(nil)

func (l *granted) Deadline() time.Time {
	return l.fixed.Deadline()
}

func (l *granted) Binding() authority.Binding { return l.binding }

func (l *granted) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	if l == nil || l.issuer == nil || inspect == nil {
		return unavailable()
	}
	if id != l.binding.ParticipantID {
		return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return l.issuer.withCurrent(ctx, &l.binding, func(_ authority.Binding, snapshot authority.Snapshot) error {
		now := l.issuer.Clock.Now()
		if err := l.fixed.Check(now); err != nil {
			return err
		}
		if now.After(snapshot.Approval.ExpiresAt) {
			return authority.Fail("AUTHORITY_EXPIRED", "computer-policy")
		}
		p, a := l.fixed.Participant(), snapshot.Approval.Clone()
		if err := cancelled(ctx); err != nil {
			return err
		}
		// Callback and response construction finish under both current owners.
		// Current expiry may shorten/refuse the lease, but cannot extend it.
		return inspect(authority.Snapshot{
			Participant: &p,
			Approval:    &a,
		})
	})
}
