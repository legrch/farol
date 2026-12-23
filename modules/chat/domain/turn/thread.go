package turn

// lane is what outlives the turns of one thread: its page-turn epoch, a context
// summary, and the Cancel of the turn that last took the epoch. A Cancel can be
// answered after that turn ended, so it is not kept on the turn.
type lane struct {
	// epoch only increases for the life of the process, also when the thread's
	// task is closed and admitted again. 0 means no turn was numbered.
	epoch uint64
	// summary is the running context summary, 0 for none.
	summary SummaryID
	// asked is the Stop the page has not answered, 0 for none.
	asked StopID
	// stop is what the page's stop evidence proved: "", unknown or cancelled.
	stop Stop
	// clicked: a click of this turn's Stop may have run, so it gets no other.
	clicked bool
}

// Epoch is the page-turn epoch of the thread's latest numbered turn.
func (r Route) Epoch(thread string) uint64 { return r.threads[thread].epoch }

// Held says whether the thread's private context is in use: a request is being
// admitted, its turn runs on the page, or it is being summarized.
func (r Route) Held(thread string) bool {
	if r.threads[thread].summary != 0 {
		return true
	}
	for _, e := range r.turns {
		if e.thread == thread && (e.stage == reserved || e.stage == admitted || e.running()) {
			return true
		}
	}
	return false
}

// current finds the turn that owns the thread.
func (r Route) current(thread string) (ID, entry, bool) {
	for id, e := range r.turns {
		if e.thread == thread && e.running() {
			return id, e, true
		}
	}
	return 0, entry{}, false
}

// Summarize takes the thread for a context summary. A summary and a turn of one
// thread never overlap, and a held request may still be preparing the context a
// summary would read.
func (r Route) Summarize(thread string) (Route, SummaryID, Code) {
	if r.drained {
		return r, 0, ProviderClosed
	}
	if r.Held(thread) {
		return r, 0, SummaryBusy
	}
	next := r.clone()
	l := next.threads[thread]
	l.summary = SummaryID(next.number())
	next.threads[thread] = l
	return next, l.summary, ""
}

// Summarized releases the thread after the summary named; the end of an earlier
// one changes nothing.
func (r Route) Summarized(thread string, summary SummaryID) Route {
	l := r.threads[thread]
	if summary == 0 || l.summary != summary {
		return r
	}
	next := r.clone()
	l.summary = 0
	next.threads[thread] = l
	return next
}
