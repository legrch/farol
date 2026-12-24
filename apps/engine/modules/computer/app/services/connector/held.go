package connector

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// checkIdle ends the hold of a check that is asked nothing more. The desktop can
// give a check up without a further call, and the longest it waits between two
// calls of one it goes on with is a Send, which it ends within three minutes.
const checkIdle = 5 * time.Minute

// checkHolds is the connector's slot as the connection checks claim it: the
// check under way holds it from its claim to its end, across the calls which
// make it up. There is one such check: a new claim settles every earlier attempt
// for good (Journal.Begin), so the hold moves to it.
type checkHolds struct {
	slot   capability.CheckSlot
	timers client.Timers
	// turn guards held. It is held over no call of another owner but the slot's.
	turn chan struct{}
	held *underWay
	// over is the newest check whose hold the owner's Stop or removal ended. No
	// step that leads to a Send is taken for it any more.
	over string
	// settle records what is left of a check that was ended so.
	settle func(id string)
}

// underWay is the check whose claim lasts between calls.
type underWay struct {
	id           string
	release      func()
	reached      reached
	asked, ended chan struct{}
}

// reached is how far the check under way got. A step which fails ends the hold
// of a check that had not passed it: a repeated step of one that had is refused
// by the journal and says nothing of the Send that may be under way.
type reached uint8

const (
	claimed reached = iota
	armed
	sent
)

// Holds makes each connection check of this owner claim the connector's slot for
// as long as it lasts. Composition calls it once, before the owner serves; an
// owner it was not called on claims nothing.
func (o *ConnectionCheckOwner) Holds(slot capability.CheckSlot, timers client.Timers) {
	o.holds = &checkHolds{slot: slot, timers: timers, turn: make(chan struct{}, 1), settle: o.settle}
}

// settle ends the attempt id for good, as Journal.Begin does with one a new
// click supersedes: what was never armed was never sent, and anything later is
// unknown. It is never sent again and never verified. A record that fails leaves
// the attempt as it was; the next owner check settles it.
func (o *ConnectionCheckOwner) settle(id string) {
	ctx := context.Background()
	if _, _, err := o.store.AdvanceConnectionCheck(ctx, id, check.RefusedBeforeSend, nil); err != nil {
		_, _, _ = o.store.AdvanceConnectionCheck(ctx, id, check.OutcomeUnknown, nil)
	}
}

// enter claims the slot for one step of the check id, which the step releases.
// A check that was ended is refused: nothing more is sent for it.
// The claim that begins or repeats an attempt names none, and a Stop under way
// refuses it.
func (h *checkHolds) enter(id string) (func(), error) {
	if h == nil {
		return func() {}, nil
	}
	if h.slot == nil || h.timers == nil {
		return nil, check.ErrBusy
	}
	if h.ended(id) {
		return nil, check.ErrRefused
	}
	take := h.slot.Check
	if id == "" {
		take = h.slot.Send
	}
	release, ok := take()
	if !ok {
		return nil, check.ErrBusy
	}
	return release, nil
}

// ended reports a check whose hold the owner's Stop or removal ended.
func (h *checkHolds) ended(id string) bool {
	if h == nil {
		return false
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	return id != "" && h.over == id
}

// keep makes the check id the one that holds the slot between calls, which ends
// any hold before it. Its caller still has the claim of its step. It is false
// where the check was ended while the step ran.
func (h *checkHolds) keep(id string, at reached) bool {
	if h == nil {
		return true
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if id != "" && h.over == id {
		return false
	}
	if h.held != nil && h.held.id == id {
		h.held.reach(at)
		return true
	}
	next := &underWay{id: id, reached: at, asked: make(chan struct{}, 1), ended: make(chan struct{})}
	release, ok := h.slot.Hold(func() { h.take(next) })
	if !ok {
		return false
	}
	h.drop()
	next.release, h.held = release, next
	go h.watch(next)
	return true
}

// take ends a hold that the slot took back, and settles its check.
func (h *checkHolds) take(held *underWay) {
	h.turn <- struct{}{}
	mine := h.held == held
	if mine {
		h.over = held.id
		h.drop()
	}
	<-h.turn
	if mine {
		h.settle(held.id)
	}
}

// ask restarts the idle time of the check id.
func (h *checkHolds) ask(id string) { h.reach(id, claimed) }

// reach records how far the check id got and restarts its idle time.
func (h *checkHolds) reach(id string, at reached) {
	if h == nil {
		return
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if h.held == nil || h.held.id != id {
		return
	}
	h.held.reach(at)
}

// reach is asked with the turn held.
func (u *underWay) reach(at reached) {
	u.reached = max(u.reached, at)
	select {
	case u.asked <- struct{}{}:
	default:
	}
}

// end frees the hold of the check id, and of no other.
func (h *checkHolds) end(id string) {
	if h == nil {
		return
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if h.held != nil && h.held.id == id {
		h.drop()
	}
}

// fail ends the hold of the check id after a step failed which leads to at,
// unless the check had got there before.
func (h *checkHolds) fail(id string, at reached) {
	if h == nil {
		return
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if h.held != nil && h.held.id == id && h.held.reached < at {
		h.drop()
	}
}

// drop frees the hold there is. The caller holds turn.
func (h *checkHolds) drop() {
	if h.held == nil {
		return
	}
	h.held.release()
	close(h.held.ended)
	h.held = nil
}

// watch drops a hold which was asked nothing for the idle time.
func (h *checkHolds) watch(held *underWay) {
	for {
		expired, stop := h.timers.Timer(checkIdle)
		select {
		case <-held.ended:
			stop()
			return
		case <-held.asked:
			stop()
		case <-expired:
			if h.expire(held) {
				return
			}
		}
	}
}

// expire ends held unless it was asked while its time ran out.
func (h *checkHolds) expire(held *underWay) bool {
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if h.held != held {
		return true
	}
	select {
	case <-held.asked:
		return false
	default:
		h.drop()
		return true
	}
}
