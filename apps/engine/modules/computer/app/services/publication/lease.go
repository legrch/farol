package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// LeaseQuery names the receipt one Settings call reads under.
type LeaseQuery struct{ Publication wire.Publication }

// LeaseResult acknowledges a matching receipt. It grants no authority.
type LeaseResult struct{}

// Lease checks whether the receipt can be pinned, even after withdrawal.
// Only the lease adapter retains the approval and checks it at every use.
func (s *Service) Lease(ctx context.Context, q LeaseQuery) (*LeaseResult, error) {
	if _, err := s.lease(ctx, q.Publication); err != nil {
		return nil, err
	}
	return &LeaseResult{}, nil
}

func (s *Service) lease(ctx context.Context, publication wire.Publication) (*lease, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.disclosed(false, s.unavailable())
	}
	snapshot, err := s.Snapshot(ctx, SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	p := snapshot.Known
	if snapshot.Unknown || p == nil || p.Publication != publication {
		return nil, s.disclosed(false, s.unavailable())
	}
	return &lease{root: s, publication: publication, approval: p.Approval}, nil
}

// matches checks the receipt under the borrowed fence and state gates.
// Settings needs no active Chat admission.
func (held Current) matches(publication wire.Publication) bool {
	return !held.Unknown && !held.Exhausted && !held.Withdrawing && held.Revision != 0 &&
		publication.Fence == strconv.FormatUint(held.Revision, 10) &&
		held.Known != nil && held.Known.Publication == publication
}

// lease is the fixed Settings lease over one current publication. One Settings
// call captures the publication and the Store revision at its first authority
// check. Chat participant admission can precede this call, but cannot change
// that revision while the native result is being prepared. No Task or Turn is
// created for a Settings action, and no request path becomes an approval.
type lease struct {
	root        *Service
	publication wire.Publication
	approval    authority.Approval
	revision    uint64
	observed    bool
}

var _ capability.CurrentOwnerApproval = (*lease)(nil)

// WithCurrent runs inspect over an independent copy of the owner approval
// while the publication is still the leased one, holding the approval
// projection for reading, then the Store's owner read, F and R.
func (l *lease) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	s := l.root
	if ctx == nil || ctx.Err() != nil || inspect == nil {
		return s.unavailable()
	}
	// A renewal publishes to the same Store, then acknowledges its current
	// projection under this barrier. Never expose an unacknowledged new expiry.
	s.projection.RLock()
	defer s.projection.RUnlock()
	fence, err := strconv.ParseUint(l.publication.Fence, 10, 64)
	if err != nil || fence == 0 {
		return s.unavailable()
	}
	published, err := strconv.ParseUint(l.publication.StoreRevision, 10, 64)
	if err != nil || published == 0 {
		return s.unavailable()
	}
	return s.store.WithOwnerApproval(ctx, func(status repo.ApprovalStatus, current *authority.Approval) error {
		// Access owner -> activation -> root state, matching the existing join.
		return Borrow(s).WithCurrent(ctx, func(held Current) error {
			identity := s.identity()
			if !held.matches(l.publication) ||
				!status.ApprovalPresent || status.Revision < published || current == nil ||
				current.OwnerID != identity.OwnerID || current.ComputerID != identity.ComputerID ||
				status.Generation != l.approval.Generation ||
				!authority.SameApprovalPolicy(*current, l.approval) ||
				!current.ExpiresAt.Equal(held.Known.CurrentApproval().ExpiresAt) || ctx.Err() != nil {
				return s.unavailable()
			}
			if status.Revision < held.Known.RefreshCount {
				return s.unavailable()
			}
			// Only acknowledged expiry-only commits are transparent to a fixed
			// Settings lease. Every other Store revision still invalidates it.
			revision := status.Revision - held.Known.RefreshCount
			if l.observed && l.revision != revision {
				return s.unavailable()
			}
			l.revision, l.observed = revision, true
			copy := current.Clone()
			return inspect(&copy)
		})
	})
}
