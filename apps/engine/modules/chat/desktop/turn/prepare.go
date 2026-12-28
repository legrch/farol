package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

// Next gives the oldest queued turn a page and names it. full says that every
// page is in use. With client.ErrNotHandedOut the named turn has ended.
func (s *Ingress) Next(ctx context.Context, deadline uint64) (handle string, full bool, err error) {
	out, err := s.turns.Next(ctx, turnsvc.NextCommand{DeadlineMillis: deadline})
	if out == nil {
		return "", false, err
	}
	return out.Handle, out.Full, err
}
