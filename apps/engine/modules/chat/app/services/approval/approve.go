package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// ApproveCommand is one explicit owner selection at the expected revision.
type ApproveCommand struct {
	ApprovalID       string
	ExpectedRevision uint64
	Observation      domainapproval.AccountObservation
}

// ApproveResult holds the private grant; only its own service accepts it.
type ApproveResult struct{ Grant *Grant }

// Approve is called ONLY by trusted composition after actual explicit owner
// selection. Each success replaces the current approval with a fresh private
// Grant. A used ID is never evicted/reused, including after withdrawal.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (*ApproveResult, error) {
	approvalID, expectedRevision, observation := cmd.ApprovalID, cmd.ExpectedRevision, cmd.Observation
	if s == nil || s.gate == nil {
		return nil, domainapproval.Invalid
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if expectedRevision != s.revision {
		return nil, domainapproval.Mismatch
	}
	if !validID(approvalID) {
		return nil, domainapproval.Invalid
	}
	if _, used := s.usedIDs[approvalID]; used {
		return nil, domainapproval.Mismatch
	}
	// Reserve one revision for withdrawal even at the uint64 boundary. The
	// lifetime ID bound makes that boundary unreachable through this public API.
	if len(s.usedIDs) >= domainapproval.MaxApprovalIDs || s.revision >= ^uint64(0)-1 {
		return nil, domainapproval.Capacity
	}
	if err := s.fresh(observation); err != nil {
		return nil, err
	}
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	s.revision++
	g := &Grant{owner: s, approval: account.Approval{Scope: s.scope, ApprovalID: approvalID, Revision: s.revision, PrincipalKey: observation.PrincipalKey}}
	s.usedIDs[approvalID] = struct{}{}
	s.current = g
	return &ApproveResult{Grant: g}, nil
}
