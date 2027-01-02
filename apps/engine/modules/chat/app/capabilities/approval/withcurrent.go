package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
)

// WithCurrent checks the exact private grant under the same owner's Gate. Caller
// supplies an independently pinned scope and selected ID, and fresh independently
// observed principal. inspect receives a value, runs synchronously without IO,
// and MUST NOT reenter this owner. Trusted composition may enter the exact
// Chat send guard in its declared Computer -> activation -> account -> Chat order;
// it must not reacquire an earlier gate. This cannot attest later provider work.
// Callback errors are classified, never disclose callback/input content, and
// imply no success. Recheck cancellation/current/time even after callback failure.
func (g *grant) WithCurrent(ctx context.Context, params capabilityport.WithCurrentParams, inspect func(account.Approval) error) error {
	if g == nil || g.owner == nil || g.owner.gate == nil || ctx == nil || inspect == nil || !validScope(params.Scope) || !validID(params.ApprovalID) {
		return domain.ErrApprovalInvalid
	}
	s := g.owner
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return err
	}
	if err := g.current(params.Scope, params.ApprovalID); err != nil {
		return err
	}
	if err := s.fresh(params.Observation); err != nil {
		return err
	}
	if params.Observation.PrincipalKey != g.approval.PrincipalKey {
		return domain.ErrApprovalMismatch
	}
	if err := s.ready(ctx); err != nil {
		return err
	}
	callbackErr := inspect(g.approval)
	if err := s.ready(ctx); err != nil {
		return err
	}
	if err := g.current(params.Scope, params.ApprovalID); err != nil {
		return err
	}
	if err := s.fresh(params.Observation); err != nil {
		return err
	}
	if err := s.ready(ctx); err != nil {
		return err
	}
	if callbackErr != nil {
		return domain.ErrApprovalUnavailable
	}
	return nil
}

var _ capabilityport.AccountGrant = (*grant)(nil)
