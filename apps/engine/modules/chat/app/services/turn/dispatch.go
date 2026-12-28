package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Dispatched are the live turns as the sender of the queued ones drives them.
type Dispatched struct{ Turns *Service }

var _ client.Turns = Dispatched{}

// Next gives the oldest queued turn a page and names it.
func (d Dispatched) Next(ctx context.Context, deadline uint64) (handle string, full bool, err error) {
	out, err := d.Turns.Next(ctx, NextCommand{DeadlineMillis: deadline})
	if out == nil {
		return "", false, err
	}
	return out.Handle, out.Full, err
}

// Send sends the message of the turn retained under handle.
func (d Dispatched) Send(ctx context.Context, handle string, deadline uint64) error {
	_, err := d.Turns.Send(ctx, SendCommand{Handle: handle, DeadlineMillis: deadline})
	return err
}
