package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Lease is the fixed Settings lease over one current publication. One Settings
// call captures the publication and the Store revision at its first authority
// check. Chat participant admission can precede this call, but cannot change
// that revision while the native result is being prepared. No Task or Turn is
// created for a Settings action, and no request path becomes an approval.
type Lease struct {
	root     *Service
	known    Known
	revision uint64
	observed bool
}

var _ capability.CurrentOwnerApproval = (*Lease)(nil)

// LeaseQuery names the receipt one Settings call reads under.
type LeaseQuery struct{ Publication connector.Publication }

// LeaseResult is the lease of the current publication.
type LeaseResult struct{ Lease *Lease }

// Lease takes the lease of the record whose receipt is exactly the queried
// one. An unknown root, no record and any other receipt refuse. Taking a lease
// claims and writes nothing, so its refusals of a known root are Refusals.
func (s *Service) Lease(ctx context.Context, q LeaseQuery) (*LeaseResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.disclosed(false, s.unavailable())
	}
	snapshot, err := s.Snapshot(ctx, SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	p := snapshot.Known
	if snapshot.Unknown || p == nil || p.Publication != q.Publication {
		return nil, s.disclosed(false, s.unavailable())
	}
	return &LeaseResult{Lease: &Lease{root: s, known: Known{Publication: p.Publication, Approval: p.Approval}}}, nil
}

// PublishedQuery names the Computer generation a publication is asked for.
type PublishedQuery struct{ Generation uint64 }

// PublishedResult is the receipt of the publication in force at it.
type PublishedResult struct{ Publication connector.Publication }

// Published answers the receipt of the publication in force now, only where it
// is of the queried Computer generation. A record whose fence was advanced was
// withdrawn and is answered to nobody. The answer is a look: whoever uses the
// receipt takes its Lease, which checks it again at every use.
func (s *Service) Published(ctx context.Context, q PublishedQuery) (*PublishedResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.disclosed(false, s.unavailable())
	}
	var found connector.Publication
	_, err := s.WithCurrent(ctx, WithCurrentQuery{Inspect: func(held Current) error {
		p := held.Known
		if held.Unknown || held.Exhausted || p == nil || p.Publication.Fence != strconv.FormatUint(held.Revision, 10) ||
			p.Approval.Generation != q.Generation {
			return s.unavailable()
		}
		found = p.Publication
		return nil
	}})
	if err != nil {
		return nil, s.disclosed(false, err)
	}
	return &PublishedResult{Publication: found}, nil
}

// WithCurrent runs inspect over an independent copy of the owner approval
// while the publication is still the leased one, holding the approval
// projection for reading, then the Store's owner read, F and R.
func (l *Lease) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	s := l.root
	if ctx == nil || ctx.Err() != nil || inspect == nil {
		return s.unavailable()
	}
	// A renewal publishes to the same Store, then acknowledges its current
	// projection under this barrier. Never expose an unacknowledged new expiry.
	s.projection.RLock()
	defer s.projection.RUnlock()
	fence, err := strconv.ParseUint(l.known.Publication.Fence, 10, 64)
	if err != nil || fence == 0 {
		return s.unavailable()
	}
	published, err := strconv.ParseUint(l.known.Publication.StoreRevision, 10, 64)
	if err != nil || published == 0 {
		return s.unavailable()
	}
	return s.store.WithOwnerApproval(ctx, func(status repo.ApprovalStatus, current *authority.Approval) error {
		// Access owner -> activation -> root state, matching the existing join.
		_, err := s.WithCurrent(ctx, WithCurrentQuery{Inspect: func(held Current) error {
			identity := s.identity()
			if held.Unknown || held.Exhausted || held.Withdrawing || held.Revision != fence ||
				held.Known == nil || held.Known.Publication != l.known.Publication ||
				!status.ApprovalPresent || status.Revision < published || current == nil ||
				current.OwnerID != identity.OwnerID || current.ComputerID != identity.ComputerID ||
				status.Generation != l.known.Approval.Generation ||
				!authority.SameApprovalPolicy(*current, l.known.Approval) ||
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
		}})
		return err
	})
}
