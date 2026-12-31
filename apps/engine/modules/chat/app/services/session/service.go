// Package session ends one fresh Chat session. It drains that session only: no
// predecessor receipt, ACK or Consume is minted.
package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Dependencies are the parts of one session's lifetime.
type Dependencies struct {
	Gate  owner.Gate
	Claim client.SessionClaim
	// Drain joins and freezes every owner of the lifetime in its order.
	Drain func(context.Context) error
	// Interrupted reports that an earlier session left a command whose outcome
	// is unknown.
	Interrupted func() bool
}

// Service is the one close of one session.
type Service struct {
	deps Dependencies
	*attempt
}

// attempt is the one claim, read and written under the gate only. Every copy of
// a Service shares it, so a copy is never a second attempt; composition builds
// the original once.
type attempt struct{ attempted bool }

func New(deps Dependencies) *Service {
	return &Service{deps: deps, attempt: &attempt{}}
}
