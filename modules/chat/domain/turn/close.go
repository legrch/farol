package turn

import (
	"slices"
	"time"
)

// Cause is why the host side of a turn ended.
type Cause uint8

const (
	EndLost Cause = iota + 1
	EndExpired
	EndClosed
)

// Ending is one ended host side: what the host hears if it still listens, the
// pending call to reject, and whether the record is released because nothing
// reached a page.
type Ending struct {
	Turn    ID
	Code    Code
	Call    string
	Release bool
}

// End ends the host side of a turn and frees its slot. A page that is running is
// not stopped: its thread stays held until it returns, and it gets no grant.
func (r Route) End(id ID, cause Cause) (Route, Ending) {
	e := r.turns[id]
	if !e.open {
		return r, Ending{}
	}
	ending := Ending{Turn: id, Code: cause.code(), Release: e.stage == admitted}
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
	return r.endAll(EndExpired, func(e entry) bool { return !e.deadline.IsZero() && !now.Before(e.deadline) })
}

// Drain refuses new holds, turns, grants, calls and summaries from here on.
// Turns that run can still report, answer an issued call and settle.
func (r Route) Drain() Route {
	r.drained = true
	return r
}

// Close drains and ends every open host side.
func (r Route) Close() (Route, []Ending) {
	return r.Drain().endAll(EndClosed, func(entry) bool { return true })
}

func (r Route) endAll(cause Cause, ends func(entry) bool) (Route, []Ending) {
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
		r, ending = r.End(id, cause)
		endings = append(endings, ending)
	}
	return r, endings
}

func (c Cause) code() Code {
	switch c {
	case EndExpired:
		return TurnExpired
	case EndClosed:
		return ProviderClosed
	}
	return HostLost
}
