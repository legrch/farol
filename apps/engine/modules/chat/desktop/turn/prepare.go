package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

var errPreparedOwnerUnknown = errors.New("chat_prepared_owner_unknown")

// capacityCode is the one refusal of a preparation: every page is in use.
const capacityCode = "CHAT_CAPACITY"

// Next gives the oldest queued turn a page and names it. full says that every
// page is in use. With client.ErrNotHandedOut the named turn has ended.
func (s *Ingress) Next(ctx context.Context, deadline uint64) (handle string, full bool, err error) {
	p, err := s.facade.PrepareNext(ctx, deadline)
	notHandedOut := p != nil && unavailable(err)
	if err != nil && !notHandedOut {
		// Only this facade's PrepareNext capacity result is known to precede
		// reservation, journal publication and browser IO. Keep the queued
		// handles; this is not permission to replace a request or retry Send.
		// Other methods and every uncertain preparation remain unknown.
		var failure *conversation.Failure
		if p == nil && errors.As(err, &failure) && failure != nil && failure.Source == "chat-conversation" && failure.Retry == "never" && failure.Code == capacityCode {
			return "", true, nil
		}
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, held := range s.handles {
		if held.Binding == p.Binding {
			if notHandedOut {
				return held.ID, false, client.ErrNotHandedOut
			}
			return held.ID, false, nil
		}
	}
	return "", false, errPreparedOwnerUnknown
}
