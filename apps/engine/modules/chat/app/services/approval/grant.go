package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// grant has no public constructor or mutable/exported authority fields. Even a
// value copy of a minted grant is not the exact private grant retained by owner.
type grant struct {
	owner    *Service
	approval account.Approval
}

func (g *grant) current(scope account.Scope, approvalID string) error {
	s := g.owner
	if s.current != g || s.revision != g.approval.Revision {
		return domainapproval.Stale
	}
	if scope != s.scope || scope != g.approval.Scope || approvalID != g.approval.ApprovalID {
		return domainapproval.Mismatch
	}
	return nil
}

// WithCurrent checks the exact private grant under the same owner's Gate. Caller
// supplies an independently pinned scope and selected ID, and fresh independently
// observed principal. inspect receives a value, runs synchronously without IO,
// and MUST NOT reenter this owner. Trusted composition may enter the exact
// Chat send guard in its declared Computer -> activation -> account -> Chat order;
// it must not reacquire an earlier gate. This cannot attest later provider work.
// Callback errors are classified, never disclose callback/input content, and
// imply no success. Recheck cancellation/current/time even after callback failure.
func (g *grant) WithCurrent(ctx context.Context, scope account.Scope, approvalID string, observation domainapproval.AccountObservation, inspect func(account.Approval) error) error {
	if g == nil || g.owner == nil || g.owner.gate == nil || ctx == nil || inspect == nil || !validScope(scope) || !validID(approvalID) {
		return domainapproval.Invalid
	}
	s := g.owner
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return err
	}
	if err := g.current(scope, approvalID); err != nil {
		return err
	}
	if err := s.fresh(observation); err != nil {
		return err
	}
	if observation.PrincipalKey != g.approval.PrincipalKey {
		return domainapproval.Mismatch
	}
	if err := s.ready(ctx); err != nil {
		return err
	}
	callbackErr := inspect(g.approval)
	if err := s.ready(ctx); err != nil {
		return err
	}
	if err := g.current(scope, approvalID); err != nil {
		return err
	}
	if err := s.fresh(observation); err != nil {
		return err
	}
	if err := s.ready(ctx); err != nil {
		return err
	}
	if callbackErr != nil {
		return domainapproval.Unavailable
	}
	return nil
}

var _ client.AccountGrant = (*grant)(nil)
