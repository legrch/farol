package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

// Send sends the message of one retained turn, with the check it was retained
// with ahead of it.
func (s *Ingress) Send(ctx context.Context, handle string, deadline uint64) error {
	_, err := s.turns.Send(ctx, turnsvc.SendCommand{Handle: handle, DeadlineMillis: deadline})
	return err
}
