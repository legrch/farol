// Package approval owns one in-memory explicit local account approval.
// It proves only a bounded snapshot check. Trusted composition separately owns
// live provider/account/workspace binding and the exact Chat send guard. There is
// no provider entitlement, authentication, persistence, observation refresh, or
// retry authority here. Unknown/mismatched observations never revoke implicitly.
package approval

import (
	"unicode"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Service must be retained by pointer, never copied. All state is protected by
// its dedicated injected Gate; no concrete synchronization belongs to app.
type Service struct {
	scope    account.Scope
	gate     domainowner.Gate
	clock    client.AccountClock
	revision uint64
	current  *grant
	usedIDs  map[string]struct{}
	lastNow  uint64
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
