package turn

// Stop is what a Cancel or the page's stop evidence comes to. The refusals say
// that nothing was clicked and nothing is written.
type Stop string

const (
	// StopAsk: the turn may have been sent, so the page may be asked to stop.
	StopAsk Stop = "ask_page"
	// StopJoin: a Stop of this turn is already out; its answer is this Cancel's
	// too.
	StopJoin Stop = "join"
	// StopCancelled is proven: the page showed the stop, or nothing was sent.
	StopCancelled Stop = "cancelled"
	StopUnknown   Stop = "outcome_unknown"
	StopChanged   Stop = "page_changed"
	StopUnbound   Stop = "not_yet_bound"
	StopIdle      Stop = "not_running"
)

// Cancellation answers a Cancel. Request names the Stop to ask the page for
// (StopAsk) or the one already out (StopJoin).
type Cancellation struct {
	Stop    Stop
	Request StopID
	Task    Write
}

// Cancel asks to cancel the turn numbered epoch. A turn without a grant that can
// have sent is cancelled here, without touching the page, and gets no later
// grant.
//
// At most one Stop of a turn is out: as the page's canceller shares one run per
// epoch, a second Cancel joins it, also after the turn settled. A Stop whose
// click may have run is the turn's only one: a later Cancel answers unknown,
// since a second click could land on what followed the first.
func (r Route) Cancel(thread string, epoch uint64) (Route, Cancellation) {
	l := r.threads[thread]
	if l.asked != 0 && epoch == l.epoch {
		return r, Cancellation{Stop: StopJoin, Request: l.asked}
	}
	if l.clicked && epoch == l.epoch && l.stop != StopCancelled {
		return r, Cancellation{Stop: StopUnknown}
	}
	// Another turn's epoch, an ended turn and one still being admitted have no
	// page of their own to stop.
	id, e, found := r.current(thread)
	if !found || e.stage != started || e.epoch != epoch {
		return r, Cancellation{Stop: StopChanged}
	}
	if l.stop == StopCancelled {
		return r, Cancellation{Stop: StopIdle}
	}
	next := r.clone()
	// A Send that undid a Stop made here, with no click, leaves the turn unknown
	// whatever is reported after it: only the page can say it was cancelled.
	if l.stop == StopUnknown || r.MayHaveSent(id) {
		l.asked = StopID(next.number())
		next.threads[thread] = l
		return next, Cancellation{Stop: StopAsk, Request: l.asked}
	}
	l.stop, e.send = StopCancelled, sendShut
	next.threads[thread], next.turns[id] = l, e
	return next, Cancellation{Stop: StopCancelled, Task: TaskCancelled}
}

// Stopped takes the page's answer to the Stop named request. Only StopCancelled
// and the refusals are believed; anything else is unknown. A refusal leaves what
// was known before it.
//
// A Stop stays out when its turn settles: a proof still counts then, while an
// unknown answer does not overwrite a settled turn. It is dropped when the next
// turn of the thread is numbered.
func (r Route) Stopped(thread string, request StopID, evidence Stop) (Route, Stop, Write) {
	l := r.threads[thread]
	if request == 0 || request != l.asked {
		return r, StopChanged, TaskUntouched
	}
	next := r.clone()
	l.asked = 0
	answer, write := evidence, TaskUntouched
	switch evidence {
	case StopCancelled:
		l.stop, l.clicked, write = StopCancelled, true, TaskCancelled
	case StopChanged, StopUnbound, StopIdle:
	default:
		answer, l.clicked = StopUnknown, true
		if _, e, found := r.current(thread); found && e.epoch == l.epoch {
			l.stop, write = StopUnknown, TaskUnknown
		}
	}
	next.threads[thread] = l
	return next, answer, write
}
