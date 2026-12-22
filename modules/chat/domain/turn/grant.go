package turn

// Permit answers a request to press Send. Only Granted permits it.
type Permit uint8

const (
	Granted Permit = iota + 1
	DeniedDrained
	// DeniedEnded: no such turn on a page, or its host side ended.
	DeniedEnded
	DeniedStale
	DeniedCancelled
	// DeniedSpent: a grant is out, or a Send may already have left.
	DeniedSpent
)

// Activation is what came back of a granted Send.
type Activation uint8

const (
	// SendNothing: the page proves it found nothing to press.
	SendNothing Activation = iota + 1
	// SendPressed: the page acknowledged the Send.
	SendPressed
	// SendDeclined: the page refused to press because it moved.
	SendDeclined
	// SendWithheld: the grant was not used.
	SendWithheld
	SendLost
	SendUnreadable
)

// MayHaveSent says whether an outcome leaves open that the Send left.
func (a Activation) MayHaveSent() bool {
	return a != SendNothing && a != SendDeclined && a != SendWithheld
}

// SendAfterStop: a report says a grant may have been used although a proven Stop
// had fenced every grant of the turn. The page broke its contract. It is a word
// for a log, never one for the host.
const SendAfterStop Code = "FAROL_ROUTE_B_SEND_AFTER_STOP"

// Reported is what a report came to. One that was not accepted changed nothing.
type Reported struct {
	Accepted bool
	Code     Code
}

// Grant gives the one outstanding permission to press Send for a turn's page,
// and its number. There is none while a Stop is out or unknown. A grant cannot
// be taken back: only the page, stopping the turn, can leave it unused.
func (r Route) Grant(id ID, epoch uint64) (Route, Permit, GrantID) {
	if r.drained {
		return r, DeniedDrained, 0
	}
	e := r.turns[id]
	if e.stage != started || !e.open {
		return r, DeniedEnded, 0
	}
	// The turn owns its thread, so its epoch is the thread's latest.
	l := r.threads[e.thread]
	switch {
	case epoch != e.epoch:
		return r, DeniedStale, 0
	case l.asked != 0 || l.stop != "":
		return r, DeniedCancelled, 0
	case e.send != sendNone:
		return r, DeniedSpent, 0
	}
	next := r.clone()
	e.send, e.grant = sendGranted, GrantID(next.number())
	next.turns[id] = e
	return next, Granted, e.grant
}

// Report takes the outcome of the outstanding grant, named by its number. Only
// proof that there was nothing to press allows another grant; anything
// unrecognized may have sent.
//
// After a proven Stop, an outcome that may have sent breaks the proof, also for
// a grant that had been reported unused: what the task ends as is unknown again,
// and only the page can say otherwise.
func (r Route) Report(id ID, epoch uint64, grant GrantID, outcome Activation) (Route, Reported) {
	e := r.turns[id]
	if e.stage != started || e.epoch != epoch || grant == 0 || e.grant != grant {
		return r, Reported{}
	}
	l := r.threads[e.thread]
	// A grant already known as possibly used says nothing new.
	broke := outcome.MayHaveSent() && l.stop == StopCancelled && e.send != sendPossible
	if !broke && e.send != sendGranted {
		return r, Reported{}
	}
	next, report := r.clone(), Reported{Accepted: true}
	switch outcome {
	case SendNothing:
		e.send = sendNone
	case SendDeclined, SendWithheld:
		e.send = sendShut
	default:
		e.send = sendPossible
	}
	if broke {
		l.stop, report.Code = StopUnknown, SendAfterStop
		next.threads[e.thread] = l
	}
	next.turns[id] = e
	return next, report
}
