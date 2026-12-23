package turn

import "math"

// Claim makes an admitted turn the current turn of its thread. A thread that is
// running another turn or being summarized refuses it.
func (r Route) Claim(id ID) (Route, Step) {
	e := r.turns[id]
	if e.stage != admitted || !e.open {
		return r, Step{Code: TurnState}
	}
	next := r.clone()
	code := ProviderClosed
	if !r.drained {
		if _, _, busy := r.current(e.thread); !busy && r.threads[e.thread].summary == 0 {
			e.stage = claimed
			next.turns[id] = e
			return next, Step{}
		}
		code = ThreadBusy
	}
	delete(next.turns, id)
	return next, Step{Code: code, Release: true}
}

// Advance numbers the claimed turn with the next epoch of its thread. It is
// taken before the first effect of the task's admission on a page or in the task
// registry, so that a Cancel which started earlier holds an older number.
func (r Route) Advance(id ID) (Route, Step) {
	e := r.turns[id]
	l := r.threads[e.thread]
	if e.stage != claimed || e.epoch != 0 || l.epoch == math.MaxUint64 {
		return r, Step{Code: TurnState}
	}
	next := r.clone()
	l.epoch++
	// A Stop still out was asked of the turn this one replaces: its answer no
	// longer counts.
	l.asked, l.stop, l.clicked = 0, "", false
	e.epoch = l.epoch
	next.threads[e.thread], next.turns[id] = l, e
	return next, Step{Epoch: l.epoch}
}

// Start records that the task admitted the turn: its page may start.
func (r Route) Start(id ID) (Route, Step) {
	e := r.turns[id]
	if e.stage != claimed || e.epoch == 0 {
		return r, Step{Code: TurnState}
	}
	next := r.clone()
	e.stage = started
	next.turns[id] = e
	return next, Step{Epoch: e.epoch}
}

// Refuse ends a claimed turn whose task or page was not admitted, with the
// admission's own code. Nothing reached a page; what a task that was admitted
// receives is its owner's to write.
func (r Route) Refuse(id ID, code Code) (Route, Settlement) {
	e := r.turns[id]
	if e.stage != claimed {
		return r, Settlement{}
	}
	next := r.clone()
	delete(next.turns, id)
	answer := Settlement{Release: true}
	if e.open {
		answer.Host, answer.Code = HostFailed, code
	}
	return next, answer
}
