package client

import "context"

// Turns drives the page of the queued turns of one Chat owner. Each call is one
// bounded page step that ends at its deadline, in milliseconds of the wall clock.
type Turns interface {
	// Next gives the oldest queued turn a page and names it. Full: every page is
	// in use and nothing was reserved. With ErrNotHandedOut the named turn has
	// ended: no page was asked for it and none will be.
	Next(ctx context.Context, deadline uint64) (handle string, full bool, err error)
	// Send asks the page to send the turn's message. The intent of the Send is
	// durable before the page is asked. After ErrNotHandedOut the message was not
	// sent, and the turn has ended with that result.
	Send(ctx context.Context, handle string, deadline uint64) error
}
