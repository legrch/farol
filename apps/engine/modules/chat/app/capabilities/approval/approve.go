package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// Approve is called ONLY by trusted composition after actual explicit owner
// selection. Each success replaces the current approval with a fresh private
// grant. A used ID is never evicted/reused, including after withdrawal.
func (s *Capability) Approve(ctx context.Context, params capabilityport.ApproveParams) (capabilityport.AccountGrant, error) {
	if s == nil || s.gate == nil {
		return nil, domain.ErrApprovalInvalid
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if params.ExpectedRevision != s.revision {
		return nil, domain.ErrApprovalMismatch
	}
	if !validID(params.ApprovalID) {
		return nil, domain.ErrApprovalInvalid
	}
	if _, used := s.usedIDs[params.ApprovalID]; used {
		return nil, domain.ErrApprovalMismatch
	}
	// Reserve one revision for withdrawal even at the uint64 boundary. The
	// lifetime ID bound makes that boundary unreachable through this public API.
	if len(s.usedIDs) >= approval.MaxApprovalIDs || s.revision >= ^uint64(0)-1 {
		return nil, domain.ErrApprovalCapacity
	}
	if err := s.fresh(params.Observation); err != nil {
		return nil, err
	}
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	s.revision++
	g := &grant{
		owner: s,
		approval: account.Approval{
			Scope:        s.scope,
			ApprovalID:   params.ApprovalID,
			Revision:     s.revision,
			PrincipalKey: params.Observation.PrincipalKey,
		},
	}
	s.usedIDs[params.ApprovalID] = struct{}{}
	s.current = g
	return g, nil
}
