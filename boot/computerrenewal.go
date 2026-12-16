package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

type renewalApprovalStore interface {
	UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error
}

// rootStore is the access Store the root holds, as its publication service
// uses it. Each call reads the root's Store; a Store without an optional
// read or write refuses it.
type rootStore struct{ root *ComputerIngress }

func approvalStatus(status accessrepo.Status) port.ApprovalStatus {
	return port.ApprovalStatus{Revision: status.Revision, Generation: status.Generation, ApprovalPresent: status.ApprovalPresent}
}
func (r rootStore) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return r.root.store.WithSnapshot(ctx, participantID, inspect)
}
func (r rootStore) Status(ctx context.Context) (port.ApprovalStatus, error) {
	status, err := r.root.store.Status(ctx)
	return approvalStatus(status), err
}
func (r rootStore) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	return r.root.store.UpdateApproval(ctx, revision, a)
}
func (r rootStore) WithOwnerApproval(ctx context.Context, inspect func(port.ApprovalStatus, *authority.Approval) error) error {
	store, ok := r.root.store.(ownerApprovalStore)
	if !ok {
		return workspacect.StoreUnavailable()
	}
	return store.WithOwnerApproval(ctx, func(status accessrepo.Status, a *authority.Approval) error { return inspect(approvalStatus(status), a) })
}
func (r rootStore) Renewable() bool {
	_, ok := r.root.store.(renewalApprovalStore)
	return ok
}
func (r rootStore) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, publish func(func() error) error) error {
	store, ok := r.root.store.(renewalApprovalStore)
	if !ok {
		return workspacect.StoreUnavailable()
	}
	return store.UpdateApprovalWithPublication(ctx, revision, a, publish)
}

// TransitionEffectSnapshot is the exact-original-intent read of a continuity
// withdrawal. Ordinary Deactivate is unusable with a pending WAL: its
// Store.Status refuses.
func (r rootStore) TransitionEffectSnapshot(ctx context.Context, original string, phase journal.Phase, planned journal.Receipt) (port.ApprovalStatus, error) {
	store, ok := r.root.store.(interface {
		TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (accessrepo.Status, error)
	})
	if !ok {
		return port.ApprovalStatus{}, workspacect.StoreUnavailable()
	}
	status, err := store.TransitionEffectSnapshot(ctx, original, phase, planned)
	return approvalStatus(status), err
}
func (r rootStore) OutcomeUnknown(err error) bool { return accessrepo.OutcomeUnknown(err) }

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() port.Clock {
	if s.clock == nil {
		return accessrepo.Clock{}
	}
	return s.clock
}

// refreshCurrentApproval refreshes the attached renewal, or the owner's own
// publication when none is attached.
func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	return s.refreshApproval(ctx, s.snapshot().Renewal)
}

// refreshApproval is one renewal attempt for scope (see publication.Refresh).
func (s *ComputerIngress) refreshApproval(ctx context.Context, scope *publication.Renewal) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Renewal: scope})
	return err
}

// withRenewalCurrent runs inspect while scope is current (see
// publication.WithRenewalCurrent).
func (s *ComputerIngress) withRenewalCurrent(ctx context.Context, scope *publication.Renewal, inspect func() error) error {
	_, err := s.root.WithRenewalCurrent(ctx, publication.WithRenewalCurrentQuery{Renewal: scope, Inspect: inspect})
	return err
}
