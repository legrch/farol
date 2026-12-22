package turn

import "time"

// Limit is how many Route B turns a host can have open at once.
const Limit = 8

// Lifetime is how long a turn may stay open; a continuation does not restart it.
const Lifetime = 15 * time.Minute

// Route holds every Route B turn of this process: the turns a Codex host asks
// Farol to run in the ChatGPT conversation of its task. It is the only owner of
// thread holds, the one turn or summary per thread, the limit, the page-turn
// epoch, the Send grant, tool calls and how a turn settles. Nothing calls it
// yet: the TypeScript provider and runtime still decide all of this.
//
// Route and Queue both exist because they keep opposite rules for two different
// products and share no state. Queue schedules the turns of the connected Go
// chat over five views: a sixth waits and an unknown turn keeps its view for
// good. Route keeps the rules a Codex host already sees: nothing waits, a ninth
// turn is refused, and a turn that ended unknown does not fence the next turn of
// its thread.
//
// A Route is a value: a transition returns the next one and its answer and never
// changes its input. The caller serializes transitions and performs effects
// between them; the time, call-ID entropy and results of effects are arguments.
// It holds IDs, digests and facts, never prompt, answer or tool text. The zero
// Route is ready to use.
type Route struct {
	turns   map[ID]entry
	threads map[string]lane
	last    ID
	asked   uint64
	drained bool
}

// ID names one admission inside a Route. It is never reused. It also names the
// one record question, admission and page run of that turn.
type ID uint64

// Where a turn can be asked the same thing twice, each question has a number of
// its own, so that a late or repeated answer is not taken for the answer to a
// later one. The numbers only increase within a Route and are never 0.
type (
	// RoundID names one response open to the host.
	RoundID uint64
	// GrantID names one permission to press Send.
	GrantID uint64
	// StopID names one Stop asked of a page.
	StopID uint64
	// SummaryID names one context summary.
	SummaryID uint64
)

// number takes the next one. It is called on a transition's own copy.
func (r *Route) number() uint64 {
	r.asked++
	return r.asked
}

// stage is how far the page side of a turn has come.
type stage uint8

const (
	// reserved: it holds its thread and a slot; the record is not answered yet.
	reserved stage = iota + 1
	// admitted: the record is written, so the host's turn exists.
	admitted
	// claimed: it is the current turn of its thread.
	claimed
	// started: the task admitted it and the page may be running.
	started
	// returned: the page run ended.
	returned
)

type sendState uint8

const (
	sendNone sendState = iota
	// sendGranted: one grant is out and not answered.
	sendGranted
	// sendPossible: a Send may have left. No second grant, ever.
	sendPossible
	// sendShut: nothing left and nothing will.
	sendShut
)

type call struct {
	id, digest, output string
}

// entry is one turn. Its host side (open: the response, its slot and its tool
// calls) and its page side (stage) end separately: a lost or expired host frees
// the slot while the page runs on and keeps the thread, and a page that ends
// with a call unanswered leaves the host side open.
type entry struct {
	thread, key, binding string
	stage                stage
	open                 bool
	deadline             time.Time
	epoch                uint64
	// round is the response open to the host, grant the latest permission.
	round RoundID
	grant GrantID
	send  sendState

	delivered, answered, broken bool

	// calls are the issued calls in order; pending means the last one.
	calls   []call
	pending bool

	// verdict and code keep what the host is still to hear of a page that
	// ended while a call was pending.
	verdict Host
	code    Code
}

// gone says nothing can happen to the turn any more. A reserved turn stays until
// its record is answered, so that a late "admitted" is known to be releasable.
func (e entry) gone() bool { return !e.open && (e.stage == admitted || e.stage == returned) }

// running is a turn that owns its thread.
func (e entry) running() bool { return e.stage == claimed || e.stage == started }

// clone copies the maps. A transition that changes a call list copies it too.
func (r Route) clone() Route {
	turns := make(map[ID]entry, len(r.turns)+1)
	for id, e := range r.turns {
		turns[id] = e
	}
	threads := make(map[string]lane, len(r.threads)+1)
	for thread, l := range r.threads {
		threads[thread] = l
	}
	r.turns, r.threads = turns, threads
	return r
}

// put stores a changed turn on a clone, dropping one that is over.
func (r Route) put(id ID, e entry) {
	if e.gone() {
		delete(r.turns, id)
		return
	}
	r.turns[id] = e
}

// Active is how many turns hold a slot.
func (r Route) Active() int {
	n := 0
	for _, e := range r.turns {
		if e.open {
			n++
		}
	}
	return n
}

// Pending is the call a round may still announce to the host. A writer asks
// before every part of a function call: none once the turn ended or broke.
func (r Route) Pending(id ID) (string, bool) {
	e := r.turns[id]
	if !e.open || e.broken || !e.pending {
		return "", false
	}
	return e.calls[len(e.calls)-1].id, true
}

// MayHaveSent says whether the turn leaves a Send possible.
func (r Route) MayHaveSent(id ID) bool {
	send := r.turns[id].send
	return send == sendGranted || send == sendPossible
}
