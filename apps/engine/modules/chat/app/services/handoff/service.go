// Package handoff owns clean retirement of empty, never-dispatched or exactly
// retained completed registries. It creates no restored conversation handles.
// Trusted boot owns root/host qualification and exact successor construction.
package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// The handoff codes live in the Chat domain; these names keep their identity.
type Code = domainhandoff.Code

const (
	Invalid   = domainhandoff.Invalid
	Refused   = domainhandoff.Refused
	Nonempty  = domainhandoff.Nonempty
	Unknown   = domainhandoff.Unknown
	Cancelled = domainhandoff.Cancelled
)

type Service struct {
	guard     domainowner.Gate
	store     repo.HandoffStore
	uncertain bool
	knownHead [32]byte
}

func New(store repo.HandoffStore) (*Service, error) {
	if store == nil {
		return nil, Invalid
	}
	guard := store.Guard()
	if guard == nil {
		return nil, Invalid
	}
	return &Service{store: store, guard: guard}, nil
}
