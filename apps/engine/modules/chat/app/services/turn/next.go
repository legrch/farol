package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

var errPreparedOwnerUnknown = errors.New("chat_prepared_owner_unknown")

// NextCommand bounds one preparation.
type NextCommand struct{ DeadlineMillis uint64 }

// NextResult names the turn that got the page. With client.ErrNotHandedOut it
// names the turn that has ended. Full: every page is in use, or work in flight held
// the question off, and the queued turns stay queued.
type NextResult struct {
	Handle string
	Full   bool
}

// Next gives the oldest queued turn a page. Every error but
// client.ErrNotHandedOut leaves the preparation unknown.
func (s *Service) Next(ctx context.Context, cmd NextCommand) (*NextResult, error) {
	binding, err := s.parts.Conversations.PrepareNext(ctx, cmd.DeadlineMillis)
	if errors.Is(err, capability.ErrFull) || errors.Is(err, capability.ErrBusy) {
		return &NextResult{Full: true}, nil
	}
	ended := errors.Is(err, client.ErrNotHandedOut)
	if err != nil && !ended {
		return nil, err
	}
	if binding == nil {
		return nil, errPreparedOwnerUnknown
	}
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	for handle, held := range s.entries {
		if held.binding == *binding {
			return &NextResult{Handle: handle}, err
		}
	}
	return nil, errPreparedOwnerUnknown
}
