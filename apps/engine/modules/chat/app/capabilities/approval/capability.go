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

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Capability must be retained by pointer, never copied. All state is protected by
// its dedicated injected Gate; no concrete synchronization belongs to app.
type Capability struct {
	scope    account.Scope
	gate     owner.Gate
	clock    clientport.AccountClock
	revision uint64
	current  *grant
	usedIDs  map[string]struct{}
	lastNow  uint64
}

func New(scope account.Scope, gate owner.Gate, clock clientport.AccountClock) (*Capability, error) {
	if !validScope(scope) || gate == nil || clock == nil {
		return nil, domain.ErrApprovalInvalid
	}
	return &Capability{
		scope:   scope,
		gate:    gate,
		clock:   clock,
		usedIDs: make(map[string]struct{}),
	}, nil
}

// grant has no public constructor or mutable/exported authority fields. Even a
// value copy of a minted grant is not the exact private grant retained by owner.
type grant struct {
	owner    *Capability
	approval account.Approval
}

func (g *grant) current(scope account.Scope, approvalID string) error {
	s := g.owner
	if s.current != g || s.revision != g.approval.Revision {
		return domain.ErrApprovalStale
	}
	if scope != s.scope || scope != g.approval.Scope || approvalID != g.approval.ApprovalID {
		return domain.ErrApprovalMismatch
	}
	return nil
}

func (s *Capability) ready(ctx context.Context) error {
	if s == nil || s.gate == nil || s.clock == nil || s.usedIDs == nil || ctx == nil {
		return domain.ErrApprovalInvalid
	}
	if ctx.Err() != nil {
		return domain.ErrApprovalCancelled
	}
	return nil
}

const maxSafeMillis = approval.MaxSafeMillis

// fresh samples a high-water clock; subtraction is safe only after ordering and
// safe-integer checks. Rollback is refused, including between callback samples.
// Failed observations may advance the clock watermark, never approval state.
func (s *Capability) fresh(observation approval.AccountObservation) error {
	if err := observation.Validate(domain.ErrApprovalInvalid); err != nil {
		return err
	}
	now := s.clock.NowMillis()
	if now == 0 || now > maxSafeMillis || now < s.lastNow {
		return domain.ErrApprovalStale
	}
	s.lastNow = now
	if !observation.FreshAt(now) {
		return domain.ErrApprovalStale
	}
	return nil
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
