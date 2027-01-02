package publication

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Lease checks whether the receipt can be pinned, even after withdrawal.
// Only the lease retains the approval and checks it at every use.
func (s *Capability) Lease(ctx context.Context, record identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	leased, err := s.lease(ctx, record)
	if err != nil {
		return nil, err
	}
	return leased, nil
}

func (s *Capability) lease(ctx context.Context, record identity.Publication) (*lease, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.disclosed(false, workspace.Unavailable())
	}
	p, unknown := s.snapshot()
	if unknown || p == nil || p.Publication != record {
		return nil, s.disclosed(false, workspace.Unavailable())
	}
	return &lease{
		root:        s,
		publication: record,
		approval:    p.Approval,
	}, nil
}

// lease is the fixed Settings lease over one current publication. One Settings
// call captures the publication and the Store revision at its first authority
// check. Chat participant admission can precede this call, but cannot change
// that revision while the native result is being prepared. No Task or Turn is
// created for a Settings action, and no request path becomes an approval.
type lease struct {
	root        *Capability
	publication identity.Publication
	approval    authority.Approval
	revision    uint64
	observed    bool
}

var _ capabilityport.CurrentOwnerApproval = (*lease)(nil)

// WithCurrent runs inspect over an independent copy of the owner approval
// while the publication is still the leased one, holding the approval
// projection for reading, then the Store's owner read, F and R.
func (l *lease) WithCurrent(ctx context.Context, inspect func(*authority.Approval) error) error {
	s := l.root
	if ctx == nil || ctx.Err() != nil || inspect == nil {
		return workspace.Unavailable()
	}
	// A renewal publishes to the same Store, then acknowledges its current
	// projection under this barrier. Never expose an unacknowledged new expiry.
	s.projection.RLock()
	defer s.projection.RUnlock()
	fence, err := strconv.ParseUint(l.publication.Fence, 10, 64)
	if err != nil || fence == 0 {
		return workspace.Unavailable()
	}
	published, err := strconv.ParseUint(l.publication.StoreRevision, 10, 64)
	if err != nil || published == 0 {
		return workspace.Unavailable()
	}
	return s.store.WithOwnerApproval(ctx, func(status repoport.ApprovalStatus, current *authority.Approval) error {
		// Access owner -> activation -> root state, matching the existing join.
		return s.WithCurrent(ctx, func(held publication.Current) error {
			named := s.identity.PublicationIdentity()
			if !held.Matches(l.publication) ||
				!status.ApprovalPresent || status.Revision < published || current == nil ||
				current.OwnerID != named.OwnerID || current.ComputerID != named.ComputerID ||
				status.Generation != l.approval.Generation ||
				!authority.SameApprovalPolicy(*current, l.approval) ||
				!current.ExpiresAt.Equal(held.Known.Expiry()) || ctx.Err() != nil {
				return workspace.Unavailable()
			}
			if status.Revision < held.Known.RefreshCount {
				return workspace.Unavailable()
			}
			// Only acknowledged expiry-only commits are transparent to a fixed
			// Settings lease. Every other Store revision still invalidates it.
			revision := status.Revision - held.Known.RefreshCount
			if l.observed && l.revision != revision {
				return workspace.Unavailable()
			}
			l.revision, l.observed = revision, true
			copy := current.Clone()
			return inspect(&copy)
		})
	})
}
