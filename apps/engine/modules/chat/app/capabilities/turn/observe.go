package turn

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Observe takes the one next step of the turn: it asks for the Send of a queued
// one, or looks at the page of one that was sent, never both. A turn that has
// nothing more to ask of a page is left as it is, and so is one whose step is
// under way. A turn that ended without its message is no failure, because its
// result says so. Every other failure of a Send leaves it unknown whether the
// message was sent, and is what a repeat answers.
func (c *Capability) Observe(ctx context.Context, params capabilityport.ObserveParams) error {
	// The attempts are read ahead of the state, so that a Send that ends between
	// the two is never followed by a look that the state did not allow. Where the
	// turn stands does not say whether it was given to its Send: another turn's
	// question may have reserved its page.
	attempted, sending, err := c.attempted(params.Handle)
	if errors.Is(err, clientport.ErrNotHandedOut) {
		return nil
	}
	if err != nil {
		return err
	}
	if sending {
		return nil
	}
	stateResult, err := c.State(context.WithoutCancel(ctx), params.Handle)
	// Work in flight held the question off, and nothing else is said.
	if errors.Is(err, capabilityport.ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	// Unsent: the turn ended without its message, so no page has news of it.
	at := stateResult.State
	if at.Unsent || at.Released || at.Phase == string(turn.Unknown) {
		return nil
	}
	if attempted {
		// No look begins for a caller that is gone, as no Send does.
		if ctx.Err() != nil {
			return nil
		}
		if params.DeadlineMillis == 0 {
			return capabilityport.ErrNoTime
		}
		// A page still has news of a turn that has its result: that it is quiet.
		err = c.look(ctx, params.Handle, params.DeadlineMillis)
	} else if !at.HasResult {
		_, err = c.Send(ctx, params.Handle)
	}
	if err != nil && !errors.Is(err, clientport.ErrNotHandedOut) {
		return err
	}
	return nil
}

// attempted reports whether the turn was given to its Send, whether that Send is
// still under way, and the failure that it or its preparation left.
func (c *Capability) attempted(handle string) (attempted, sending bool, err error) {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	err, attempted = c.attempts[handle]
	return attempted, attempted && c.sending == handle, err
}

// look takes at most one event of the page of a turn that was sent. An
// observation that was held off took nothing that is not written, and its event is
// served again; one that no browser was given read nothing, and the turn goes on.
// Both are answered like one that found no news, so that the caller asks again at
// its own pace: a refusal would end its response. The end of the pipe cuts the
// read itself; what was read is written.
func (c *Capability) look(ctx context.Context, handle string, deadline uint64) error {
	held, err := c.find(handle)
	if err != nil {
		return err
	}
	err = held.live.Observe(context.WithoutCancel(ctx), deadline)
	if err != nil && !errors.Is(err, capabilityport.ErrBusy) && !errors.Is(err, clientport.ErrNotHandedOut) {
		return err
	}
	return nil
}
