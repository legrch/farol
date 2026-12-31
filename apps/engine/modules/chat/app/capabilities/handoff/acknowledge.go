package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// Acknowledge returns a durable ACK head digest for the initiating host to retain
// before terminal observation. It is never inferred from receipt publication.
func (s *Capability) Acknowledge(ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	a := ack
	if s == nil || s.guard == nil {
		return [32]byte{}, domain.ErrHandoffInvalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return [32]byte{}, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return [32]byte{}, err
	}
	r, err := h.Acknowledge(a)
	if err != nil {
		return [32]byte{}, err
	}
	out, err := s.publish(ctx, h, r)
	if err != nil {
		return [32]byte{}, err
	}
	return out.Digest, nil
}
