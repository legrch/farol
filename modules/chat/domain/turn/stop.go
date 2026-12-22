package turn

// Stop is what a Cancel or the page's stop evidence comes to. The refusals say
// that nothing was clicked and nothing is written.
type Stop string

const (
	// StopAsk: the turn may have been sent, so the page may be asked to stop.
	StopAsk Stop = "ask_page"
	// StopCancelled is proven: the page showed the stop, or nothing was sent.
	StopCancelled Stop = "cancelled"
	StopUnknown   Stop = "outcome_unknown"
	StopChanged   Stop = "page_changed"
	StopUnbound   Stop = "not_yet_bound"
	StopIdle      Stop = "not_running"
)

// Cancel asks to cancel the turn numbered epoch. A turn without a grant that can
// have sent is cancelled here, without touching the page, and gets no later
// grant.
func (r Route) Cancel(thread string, epoch uint64) (Route, Stop, Write) {
	// Another turn's epoch, an ended turn and one still being admitted have no
	// page of their own to stop.
	id, e, found := r.current(thread)
	if !found || e.stage != started || e.epoch != epoch {
		return r, StopChanged, TaskUntouched
	}
	l := r.threads[thread]
	if l.stop == StopCancelled {
		return r, StopIdle, TaskUntouched
	}
	next := r.clone()
	if r.MayHaveSent(id) {
		l.asked = true
		next.threads[thread] = l
		return next, StopAsk, TaskUntouched
	}
	l.stop, e.send = StopCancelled, sendShut
	next.threads[thread], next.turns[id] = l, e
	return next, StopCancelled, TaskCancelled
}

// Stopped takes the page's answer to a Stop it was asked for. Only StopCancelled
// and the refusals are believed; anything else is unknown. A proof still counts
// after the turn settled, while an unknown one does not overwrite a settled turn.
func (r Route) Stopped(thread string, epoch uint64, evidence Stop) (Route, Stop, Write) {
	l := r.threads[thread]
	if epoch != l.epoch || !l.asked {
		return r, StopChanged, TaskUntouched
	}
	next := r.clone()
	l.asked = false
	answer, write := evidence, TaskUntouched
	switch evidence {
	case StopCancelled:
		l.stop, write = StopCancelled, TaskCancelled
	case StopChanged, StopUnbound, StopIdle:
	default:
		answer = StopUnknown
		if _, e, found := r.current(thread); found && e.epoch == epoch {
			l.stop, write = StopUnknown, TaskUnknown
		}
	}
	next.threads[thread] = l
	return next, answer, write
}
