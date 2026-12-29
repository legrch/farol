// Package session ends one fresh Chat session. It drains that session only: no
// predecessor receipt, ACK or Consume is minted.
package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// CloseCommand reports a request the adapter could not admit: it is refused
// under the same gate and claims nothing.
type CloseCommand struct{ Malformed bool }

type CloseResult struct{}

// Close drains the session once. The claim is verified before the first step
// and again after the last, so a claim lost meanwhile is never reported drained.
func (s *Service) Close(ctx context.Context, cmd CloseCommand) (*CloseResult, error) {
	d := s.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if s.attempted || cmd.Malformed {
		return nil, Refused
	}
	s.attempted = true
	if d.Claim.Verify() != nil || d.Drain(ctx) != nil || d.Claim.Verify() != nil {
		return nil, Unconfirmed
	}
	return &CloseResult{}, nil
}

type Code string

func (c Code) Error() string { return string(c) }

const (
	Refused     Code = "FRESH_SESSION_CLOSE_REFUSED"
	Unconfirmed Code = "FRESH_SESSION_DRAIN_UNCONFIRMED"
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

func New(deps Dependencies) *Service { return &Service{deps: deps, attempt: &attempt{}} }
