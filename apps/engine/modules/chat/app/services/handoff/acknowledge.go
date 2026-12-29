package handoff

import (
	"context"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// Acknowledge returns a durable ACK head digest for the initiating host to retain
// before terminal observation. It is never inferred from receipt publication.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	a := cmd.ACK
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.Acknowledge(a)
	if err != nil {
		return nil, err
	}
	out, err := s.publish(ctx, h, r)
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{Digest: out.Digest}, nil
}

// AcknowledgeCommand is the initiating host's explicit acknowledgement.
type AcknowledgeCommand struct{ ACK domainhandoff.ACK }

// AcknowledgeResult is the durable ACK head digest.
type AcknowledgeResult struct{ Digest [32]byte }
