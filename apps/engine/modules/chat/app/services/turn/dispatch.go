package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Dispatched are the live turns as their sender drives them.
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
	if errors.Is(err, capability.ErrBusy) {
		return client.ErrHeldOff
	}
	return err
}

// Stand reads where the turn retained under handle stands.
func (d Dispatched) Stand(ctx context.Context, handle string) (client.TurnStanding, error) {
	out, err := d.Turns.State(ctx, StateQuery{Handle: handle})
	if errors.Is(err, capability.ErrBusy) {
		return client.TurnStanding{Busy: true}, nil
	}
	if err != nil {
		return client.TurnStanding{}, err
	}
	at := out.State
	return client.TurnStanding{Ended: at.HasResult, Unsent: at.Unsent, Released: at.Released, Unknown: at.Phase == string(turn.Unknown)}, nil
}

// Observe takes at most one event of the page of the turn retained under handle.
func (d Dispatched) Observe(ctx context.Context, handle string, deadline uint64) error {
	_, err := d.Turns.Observe(ctx, ObserveCommand{Handle: handle, DeadlineMillis: deadline})
	return err
}
