package turn

// lane is what outlives the turns of one thread: its page-turn epoch, a context
// summary, and the Cancel of the turn that last took the epoch. A Cancel can be
// answered after that turn ended, so it is not kept on the turn.
type lane struct {
	// epoch only increases for the life of the process, also when the thread's
	// task is closed and admitted again. 0 means no turn was numbered.
	epoch   uint64
	summary bool
	// asked: the page was asked to stop and has not answered.
	asked bool
	// stop is what the page's stop evidence proved: "", unknown or cancelled.
	stop Stop
}

// Epoch is the page-turn epoch of the thread's latest numbered turn.
func (r Route) Epoch(thread string) uint64 { return r.threads[thread].epoch }

// Held says whether the thread's private context is in use: a request is being
// admitted, its turn runs on the page, or it is being summarized.
func (r Route) Held(thread string) bool {
	if r.threads[thread].summary {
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
func (r Route) Summarize(thread string) (Route, Code) {
	if r.drained {
		return r, ProviderClosed
	}
	if r.Held(thread) {
		return r, SummaryBusy
	}
	next := r.clone()
	l := next.threads[thread]
	l.summary = true
	next.threads[thread] = l
	return next, ""
}

// Summarized releases the thread after its summary.
func (r Route) Summarized(thread string) Route {
	l, ok := r.threads[thread]
	if !ok || !l.summary {
		return r
	}
	next := r.clone()
	l.summary = false
	next.threads[thread] = l
	return next
}
