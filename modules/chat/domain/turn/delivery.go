package turn

// Deliver records that the stream delivered output to the host; answer marks
// answer text rather than a status or commentary item. The adapter owns the
// numbering and the text. Output of a turn that is not open on a page breaks
// its stream, so that it cannot settle as never submitted. A settled turn is
// past all output: what arrives late for it changes nothing.
func (r Route) Deliver(id ID, answer bool) (Route, Code) {
	e := r.turns[id]
	if e.broken || e.stage == returned {
		return r, StreamInvalid
	}
	if e.stage != started || !e.open {
		next, _ := r.Break(id)
		return next, StreamInvalid
	}
	next := r.clone()
	e.delivered, e.answered = true, e.answered || answer
	next.turns[id] = e
	return next, ""
}

// Break records that the page's stream did not continue what was delivered. It
// is permanent.
func (r Route) Break(id ID) (Route, Code) {
	e, found := r.turns[id]
	if !found || e.broken || e.stage == returned {
		return r, StreamInvalid
	}
	next := r.clone()
	e.broken = true
	next.turns[id] = e
	return next, StreamInvalid
}
