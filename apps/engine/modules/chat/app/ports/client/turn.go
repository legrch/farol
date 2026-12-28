package client

import (
	"context"
	"errors"
)

// ErrHeldOff: work in flight held a Send off before anything was written or asked
// of a page. The turn still has its page and may be sent.
var ErrHeldOff = errors.New("the send was held off")

// Turns drives the pages of the turns of one Chat owner. Each call with a deadline
// is one bounded page step that ends at it, in milliseconds of the wall clock.
type Turns interface {
	// Next gives the oldest queued turn a page and names it. Full: every page is
	// in use, or work in flight held the question off, and nothing was reserved. With ErrNotHandedOut the named turn has
	// ended: no page was asked for it and none will be.
	Next(ctx context.Context, deadline uint64) (handle string, full bool, err error)
	// Send asks the page to send the turn's message. The intent of the Send is
	// durable before the page is asked. After ErrNotHandedOut the message was not
	// sent, and the turn has ended with that result; after ErrHeldOff it goes on.
	Send(ctx context.Context, handle string, deadline uint64) error
	// Stand reads where the turn stands and asks no page.
	Stand(ctx context.Context, handle string) (TurnStanding, error)
	// Observe takes at most one event of the page of a turn that was sent. Without
	// an error the turn goes on as it is, whether or not there was news, or it had
	// nothing more to show.
	Observe(ctx context.Context, handle string, deadline uint64) error
}

// TurnStanding is where a turn stands between its page steps.
type TurnStanding struct {
	// Busy: work in flight held the question off, and nothing else is said.
	Busy bool
	// Ended: the turn has a result. Its page may still have to show that it is
	// quiet. Unsent: the turn ended without its message, so no page has news of it.
	Ended, Unsent bool
	// Released: the turn gave its page back.
	Released bool
	// Unknown: what became of the turn is not known and will not be.
	Unknown bool
}
