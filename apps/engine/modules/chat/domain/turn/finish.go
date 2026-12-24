package turn

// PageState is how a page run ended. NotSubmitted is the page's proof that
// nothing was submitted; the zero value and PageUnknown prove nothing.
type PageState uint8

const (
	PageUnknown PageState = iota
	PageCompleted
	PageNotSubmitted
)

// Page is the end of a page run.
type Page struct {
	State PageState
	// Code is the page's own code, empty when it completed.
	Code Code
	// Matches: the final text is the answer that was delivered.
	Matches bool
}

// Host is what the host hears of a turn.
type Host uint8

const (
	// HostNothing: the host side already ended.
	HostNothing Host = iota
	HostCompleted
	HostFailed
	// HostWaiting: a call is pending; the end follows its accepted output.
	HostWaiting
)

// Write is what the task lifecycle receives.
type Write uint8

const (
	TaskUntouched Write = iota
	TaskIdle
	TaskUnknown
	TaskCancelled
)

// Settlement answers, at once, what the host hears (Code with HostFailed),
// whether the durable record is released, whether the delivered context is
// acknowledged and what the task lifecycle receives.
type Settlement struct {
	Host        Host
	Code        Code
	Release     bool
	Acknowledge bool
	Task        Write
}

// Settle ends the page run of a turn and frees its thread.
//
// The task, the host, the record and the acknowledgement all follow the checked
// result: a claim the turn does not support is unknown for each of them. A page
// does not support "nothing was submitted" while a grant is unreported or was
// reported as possibly used: only its report that it pressed nothing does. A
// grant still unreported when the owner drains also leaves the task unknown,
// since its click may yet follow.
func (r Route) Settle(id ID, page Page) (Route, Settlement) {
	e := r.turns[id]
	if e.stage != started {
		return r, Settlement{}
	}
	if page.State != PageCompleted && page.State != PageNotSubmitted {
		page.State = PageUnknown
	}
	complete := e.open && !e.broken && page.State == PageCompleted && page.Code == "" &&
		page.Matches && e.answered && !e.pending
	invalid := Code("")
	switch {
	case e.broken:
		invalid = StreamInvalid
	case page.State == PageCompleted && !complete,
		page.State == PageNotSubmitted && (r.MayHaveSent(id) || e.delivered || len(e.calls) > 0):
		invalid = ResultInvalid
	}
	final := page.State
	if invalid != "" {
		final = PageUnknown
	}
	answer := Settlement{
		Release:     final == PageNotSubmitted,
		Acknowledge: final == PageCompleted,
		Task:        r.threads[e.thread].lifecycle(final, r.drained && e.send == sendGranted),
	}
	next := r.clone()
	e.stage = returned
	if e.open {
		e.verdict = HostCompleted
		if !complete {
			e.verdict, e.code = HostFailed, first(invalid, page.Code, ResultInvalid)
		}
		if e.pending {
			answer.Host = HostWaiting
		} else {
			answer.Host, answer.Code, e.open = e.verdict, e.code, false
		}
	}
	next.put(id, e)
	return next, answer
}

// lifecycle is what the checked end of a page run leaves on the task. A proven
// Stop stands, and after an unproven one the page can no longer say the turn
// ended normally.
func (l lane) lifecycle(state PageState, unreported bool) Write {
	switch {
	case l.stop == StopCancelled:
		return TaskUntouched
	case l.stop == StopUnknown || state == PageUnknown || unreported:
		return TaskUnknown
	}
	return TaskIdle
}

func first(codes ...Code) Code {
	for _, value := range codes {
		if value != "" {
			return value
		}
	}
	return ""
}
