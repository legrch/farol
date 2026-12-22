package turn

import (
	"slices"
	"time"
)

// Ending is one ended host side: what the host hears if it still listens, the
// pending call to reject, and whether the record is released because nothing
// reached a page.
type Ending struct {
	Turn ID
	// Round names the response the host side was on.
	Round   RoundID
	Code    Code
	Call    string
	Release bool
}

// Lost ends the host side of a turn whose open response, named by its round,
// could not be written. A late report about an earlier response changes nothing.
func (r Route) Lost(id ID, round RoundID) (Route, Ending) {
	if r.turns[id].round != round {
		return r, Ending{}
	}
	return r.end(id, HostLost)
}

// end frees the slot of a turn. A page that is running is not stopped: its
// thread stays held until it returns, and it gets no grant.
func (r Route) end(id ID, code Code) (Route, Ending) {
	e := r.turns[id]
	if !e.open {
		return r, Ending{}
	}
	ending := Ending{Turn: id, Round: e.round, Code: code, Release: e.stage == admitted}
	if e.pending {
		ending.Call = e.calls[len(e.calls)-1].id
	}
	next := r.clone()
	e.open, e.pending = false, false
	next.put(id, e)
	return next, ending
}

// Expire ends every turn whose lifetime has passed.
func (r Route) Expire(now time.Time) (Route, []Ending) {
	return r.endAll(TurnExpired, func(e entry) bool { return !e.deadline.IsZero() && !now.Before(e.deadline) })
}

// Drain refuses new holds, turns, grants, calls and summaries from here on.
// Turns that run can still report, answer an issued call and settle.
func (r Route) Drain() Route {
	r.drained = true
	return r
}

// Close drains and ends every open host side. It cannot promise that no click
// follows: a grant given before it may still be used, so such a turn keeps its
// record and its task ends unknown.
func (r Route) Close() (Route, []Ending) {
	return r.Drain().endAll(ProviderClosed, func(entry) bool { return true })
}

func (r Route) endAll(code Code, ends func(entry) bool) (Route, []Ending) {
	var ids []ID
	for id, e := range r.turns {
		if e.open && ends(e) {
			ids = append(ids, id)
		}
	}
	// Endings are told in admission order, not in the order of a map.
	slices.Sort(ids)
	var endings []Ending
	for _, id := range ids {
		var ending Ending
		r, ending = r.end(id, code)
		endings = append(endings, ending)
	}
	return r, endings
}
