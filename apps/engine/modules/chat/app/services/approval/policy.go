// Package approval owns one in-memory explicit local account approval.
// It proves only a bounded snapshot check. Trusted composition separately owns
// live provider/account/workspace binding and the exact Chat send guard. There is
// no provider entitlement, authentication, persistence, observation refresh, or
// retry authority here. Unknown/mismatched observations never revoke implicitly.
package approval

import (
	"context"
	"unicode"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

const maxSafeMillis = domainapproval.MaxSafeMillis

// Service must be retained by pointer, never copied. All state is protected by
// its dedicated injected Gate; no concrete synchronization belongs to app.
type Service struct {
	scope    account.Scope
	gate     domainowner.Gate
	clock    client.AccountClock
	revision uint64
	current  *Grant
	usedIDs  map[string]struct{}
	lastNow  uint64
}

// Grant has no public constructor or mutable/exported authority fields. Even a
// value copy of a minted Grant is not the exact private grant retained by owner.
type Grant struct {
	owner    *Service
	approval account.Approval
}

func New(scope account.Scope, gate domainowner.Gate, clock client.AccountClock) (*Service, error) {
	if !validScope(scope) || gate == nil || clock == nil {
		return nil, domainapproval.Invalid
	}
	return &Service{scope: scope, gate: gate, clock: clock, usedIDs: make(map[string]struct{})}, nil
}

func validID(value string) bool {
	if len(value) == 0 || len(value) > 120 || !utf8.ValidString(value) {
		return false
	}
	for _, ch := range value {
		if ch <= 32 || unicode.IsControl(ch) {
			return false
		}
	}
	return true
}

func validScope(scope account.Scope) bool {
	return validID(scope.ProfileID) && validID(scope.BackendGeneration) && validID(scope.OwnerID) && validID(scope.SessionID)
}

func (s *Service) ready(ctx context.Context) error {
	if s == nil || s.gate == nil || s.clock == nil || s.usedIDs == nil || ctx == nil {
		return domainapproval.Invalid
	}
	if ctx.Err() != nil {
		return domainapproval.Cancelled
	}
	return nil
}

// fresh samples a high-water clock; subtraction is safe only after ordering and
// safe-integer checks. Rollback is refused, including between callback samples.
// Failed observations may advance the clock watermark, never approval state.
func (s *Service) fresh(observation domainapproval.AccountObservation) error {
	if err := observation.Validate(domainapproval.Invalid); err != nil {
		return err
	}
	now := s.clock.NowMillis()
	if now == 0 || now > maxSafeMillis || now < s.lastNow {
		return domainapproval.Stale
	}
	s.lastNow = now
	if !observation.FreshAt(now) {
		return domainapproval.Stale
	}
	return nil
}

func (g *Grant) current(scope account.Scope, approvalID string) error {
	s := g.owner
	if s.current != g || s.revision != g.approval.Revision {
		return domainapproval.Stale
	}
	if scope != s.scope || scope != g.approval.Scope || approvalID != g.approval.ApprovalID {
		return domainapproval.Mismatch
	}
	return nil
}

// Present reports that the grant is not a typed nil.
func (g *Grant) Present() bool { return g != nil }

// WithCurrent checks the exact private Grant under the same owner's Gate. Caller
// supplies an independently pinned scope and selected ID, and fresh independently
// observed principal. inspect receives a value, runs synchronously without IO,
// and MUST NOT reenter this owner. Trusted composition may enter the exact
// Chat send guard in its declared Computer -> activation -> account -> Chat order;
// it must not reacquire an earlier gate. This cannot attest later provider work.
// Callback errors are classified, never disclose callback/input content, and
// imply no success. Recheck cancellation/current/time even after callback failure.
func (g *Grant) WithCurrent(ctx context.Context, scope account.Scope, approvalID string, observation domainapproval.AccountObservation, inspect func(account.Approval) error) error {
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

var _ client.ConsentGrant = (*Grant)(nil)
