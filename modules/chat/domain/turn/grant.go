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

// Grant gives the one outstanding permission to press Send for a turn's page,
// and its number. There is none while a Stop is out or unknown.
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
func (r Route) Report(id ID, epoch uint64, grant GrantID, outcome Activation) (Route, bool) {
	e := r.turns[id]
	if e.stage != started || e.epoch != epoch || e.send != sendGranted || e.grant != grant {
		return r, false
	}
	next := r.clone()
	switch outcome {
	case SendNothing:
		e.send = sendNone
	case SendDeclined, SendWithheld:
		e.send = sendShut
	default:
		e.send = sendPossible
	}
	next.turns[id] = e
	return next, true
}
