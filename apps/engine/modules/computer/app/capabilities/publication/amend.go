package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Amend replaces, in place, what the named publication carries for another
// owner. The fence, the approval and the receipt stay, so whoever is bound to the
// publication stays bound. A publication that was withdrawn or replaced is left
// alone. It answers whether the publication carries the new selection. choose
// runs outside every gate.
func (s *Capability) Amend(ctx context.Context, publication wire.Publication, choose func(context.Context, authority.Approval) (any, error)) (bool, error) {
	if ctx == nil || ctx.Err() != nil || choose == nil {
		return false, s.unavailable()
	}
	s.state.Lock()
	held := s.known.Clone()
	s.state.Unlock()
	if held == nil || held.Publication != publication {
		return false, nil
	}
	fence, err := strconv.ParseUint(held.Publication.Fence, 10, 64)
	if err != nil {
		return false, err
	}
	selected, err := choose(ctx, held.Approval)
	if err != nil {
		return false, err
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown || s.activation.Exhausted || s.activation.Withdrawing || s.activation.Revision != fence || s.known == nil || s.known.Publication != publication {
		return false, nil
	}
	s.known.Task = selected
	return true, nil
}
