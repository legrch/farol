// Package session ends one fresh Chat session. It drains that session only: no
// predecessor receipt, ACK or Consume is minted.
package session

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Deps are the parts of one session's lifetime.
type Deps struct {
	Gate  owner.Gate
	Claim clientport.SessionGuard
	// Drain joins and freezes every owner of the lifetime in its order.
	Drain capabilityport.SessionDrain
	// History reports that an earlier session left a command whose outcome
	// is unknown.
	History clientport.ProcessHistory
}

// Service is the one close of one session.
type Service struct {
	deps Deps
	*attempt
}

// attempt is the one claim, read and written under the gate only. Every copy of
// a Service shares it, so a copy is never a second attempt; composition builds
// the original once.
type attempt struct {
	attempted bool
}

func New(deps Deps) *Service {
	return &Service{
		deps:    deps,
		attempt: &attempt{},
	}
}
