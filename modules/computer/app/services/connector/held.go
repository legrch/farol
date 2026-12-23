package connector

import (
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	check "github.com/legrch/farol/modules/computer/domain/connector"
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
	o.holds = &checkHolds{slot: slot, timers: timers, turn: make(chan struct{}, 1)}
}

// enter claims the slot for one step. The step releases it unless it keeps it
// for the check under way.
func (h *checkHolds) enter() (func(), error) {
	if h == nil {
		return func() {}, nil
	}
	if h.slot == nil || h.timers == nil {
		return nil, check.ErrBusy
	}
	release, ok := h.slot.Check()
	if !ok {
		return nil, check.ErrBusy
	}
	return release, nil
}

// keep makes release the hold of the check id, which ends any hold before it.
func (h *checkHolds) keep(id string, release func(), at reached) {
	if h == nil {
		return
	}
	h.turn <- struct{}{}
	defer func() { <-h.turn }()
	if h.held != nil && h.held.id == id {
		at = max(at, h.held.reached)
	}
	h.drop()
	h.held = &underWay{id: id, release: release, reached: at, asked: make(chan struct{}, 1), ended: make(chan struct{})}
	go h.watch(h.held)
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
	h.held.reached = max(h.held.reached, at)
	select {
	case h.held.asked <- struct{}{}:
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
