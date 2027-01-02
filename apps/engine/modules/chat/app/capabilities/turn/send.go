package turn

import (
	"context"
	"errors"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Send gives the turn a page and sends it. client.ErrNotHandedOut says that the
// message was not sent and that the turn has ended; any other error leaves it
// unknown whether the message was sent. A repeat returns the first attempt's own
// answer and asks the page nothing.
func (c *Capability) Send(ctx context.Context, handle string) (bool, error) {
	known, free := c.enter(handle)
	if known != nil {
		return known.result()
	}
	if !free {
		return false, nil
	}
	defer c.leave()
	sent, err := c.send(ctx, handle)
	if err != nil {
		// A page that may be reserved, and a message that may be sent, are not
		// asked for again.
		c.record(handle, err)
		return false, err
	}
	return sent, nil
}

// step bounds one page step. The browser exchange refuses more than 15 seconds.
const step = 12 * time.Second

var (
	// errCrossed: a second page was given to a turn that has one.
	errCrossed              = errors.New("chat_dispatch_crossed")
	errPreparedOwnerUnknown = errors.New("chat_prepared_owner_unknown")
)

// send takes at most two page steps. The turn counts as sent before its page is
// asked. A step that was begun outlives its caller, so that what came of it is
// written; the page's own deadline and the end of its pipe bound it. No step
// begins for a caller that is gone: the turn stays queued.
func (c *Capability) send(ctx context.Context, wanted string) (bool, error) {
	step := context.WithoutCancel(ctx)
	if !c.reserved[wanted] {
		if ctx.Err() != nil {
			return false, nil
		}
		handle, full, err := c.next(step, c.deadline())
		// The refusal belongs to the turn that ended. The wanted one stays queued.
		if errors.Is(err, clientport.ErrNotHandedOut) && handle != wanted {
			c.record(handle, err)
			return false, nil
		}
		if err != nil || full {
			return false, err
		}
		if c.reserved[handle] {
			return false, errCrossed
		}
		// The page goes to the oldest queued turn. One that is not the wanted turn
		// keeps it for its own Send, and the wanted one waits for the next question.
		if handle != wanted {
			c.reserved[handle] = true
			return false, nil
		}
	}
	// The caller may have left while the page was prepared. The page stays the
	// turn's.
	if ctx.Err() != nil {
		c.reserved[wanted] = true
		return false, nil
	}
	delete(c.reserved, wanted)
	c.begin(wanted)
	err := c.sendPage(step, wanted, c.deadline())
	if errors.Is(err, capabilityport.ErrBusy) {
		// Nothing was written or asked. The turn has its page and waits on.
		c.undo(wanted)
		c.reserved[wanted] = true
		return false, nil
	}
	return true, err
}

// next gives the oldest queued turn a page and names it. Full: every page is in
// use, or work in flight held the question off, and the queued turns stay queued.
// With client.ErrNotHandedOut the named turn has ended. Every other error leaves
// the preparation unknown.
func (c *Capability) next(ctx context.Context, deadline uint64) (handle string, full bool, err error) {
	binding, err := c.parts.Conversations.PrepareNext(ctx, deadline)
	if errors.Is(err, capabilityport.ErrFull) || errors.Is(err, capabilityport.ErrBusy) {
		return "", true, nil
	}
	ended := errors.Is(err, clientport.ErrNotHandedOut)
	if err != nil && !ended {
		return "", false, err
	}
	if binding == nil {
		return "", false, errPreparedOwnerUnknown
	}
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	for handle, held := range c.entries {
		if held.binding == *binding {
			return handle, false, err
		}
	}
	return "", false, errPreparedOwnerUnknown
}

// sendPage asks the page of the turn retained under handle to send its message,
// after the check the turn was retained with.
func (c *Capability) sendPage(ctx context.Context, handle string, deadline uint64) error {
	c.parts.Gate.Lock()
	held := c.entries[handle]
	if held == nil {
		c.parts.Gate.Unlock()
		return capabilityport.ErrHandleRefused
	}
	if held.phase != idle {
		c.parts.Gate.Unlock()
		return capabilityport.ErrBusy
	}
	defer func() {
		c.parts.Gate.Lock()
		held.phase = idle
		c.parts.Gate.Unlock()
	}()
	if held.beforeSend != nil {
		held.phase = checking
		c.parts.Gate.Unlock()
		if err := held.beforeSend(ctx); err != nil {
			return err
		}
		// A replacement may have won while the guard ran outside the gate.
		c.parts.Gate.Lock()
		if c.entries[handle] != held {
			c.parts.Gate.Unlock()
			return capabilityport.ErrHandleRefused
		}
	}
	// Pin only this entry. Other turns remain available throughout browser IO.
	held.phase = sending
	c.parts.Gate.Unlock()
	return held.live.Send(ctx, deadline)
}

// attempt is what came of an earlier Send.
type attempt struct {
	err error
}

func (a attempt) result() (bool, error) {
	if a.err != nil {
		return false, a.err
	}
	return true, nil
}

// enter answers the earlier attempt of the turn or takes the page. While another
// step is under way it takes nothing and answers only a failure, which is final:
// an attempt without one may be the step under way.
func (c *Capability) enter(handle string) (known *attempt, free bool) {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	if err := c.attempts[handle]; err != nil {
		return &attempt{err}, false
	}
	if c.busy {
		return nil, false
	}
	if err, sent := c.attempts[handle]; sent {
		return &attempt{err}, false
	}
	c.busy = true
	return nil, true
}

func (c *Capability) leave() {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	c.busy, c.sending = false, ""
}

// begin counts the turn as sent, ahead of its Send.
func (c *Capability) begin(handle string) {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	c.attempts[handle], c.sending = nil, handle
}

// undo takes back begin for a Send that did not begin.
func (c *Capability) undo(handle string) {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	delete(c.attempts, handle)
	c.sending = ""
}

func (c *Capability) record(handle string, err error) {
	c.parts.Pages.Lock()
	defer c.parts.Pages.Unlock()
	c.attempts[handle] = err
}

func (c *Capability) deadline() uint64 {
	return c.parts.Clock.NowMillis() + uint64(step.Milliseconds())
}
