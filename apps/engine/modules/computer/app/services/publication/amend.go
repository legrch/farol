package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// AmendCommand derives again what one publication carries for another owner,
// from the approval it was published with.
type AmendCommand struct {
	Publication wire.Publication
	Select      func(context.Context, authority.Approval) (any, error)
}

// AmendResult says whether the publication carries the new selection.
type AmendResult struct{ Amended bool }

// Amend replaces, in place, what the named publication carries for another
// owner. The fence, the approval and the receipt stay, so whoever is bound to the
// publication stays bound. A publication that was withdrawn or replaced is left
// alone. Select runs outside every gate.
func (s *Service) Amend(ctx context.Context, cmd AmendCommand) (*AmendResult, error) {
	if ctx == nil || ctx.Err() != nil || cmd.Select == nil {
		return nil, s.unavailable()
	}
	s.state.Lock()
	held := s.knownCopy()
	s.state.Unlock()
	if held == nil || held.Publication != cmd.Publication {
		return &AmendResult{}, nil
	}
	fence, err := strconv.ParseUint(held.Publication.Fence, 10, 64)
	if err != nil {
		return nil, err
	}
	selected, err := cmd.Select(ctx, held.Approval)
	if err != nil {
		return nil, err
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown || s.activation.Exhausted || s.activation.Withdrawing || s.activation.Revision != fence || s.known == nil || s.known.Publication != cmd.Publication {
		return &AmendResult{}, nil
	}
	s.known.Task = selected
	return &AmendResult{Amended: true}, nil
}
