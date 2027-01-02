package audit

import (
	"slices"
	"time"
)

const (
	observerSlots = 1024
	observerStep  = 5 * time.Second
	observerSteps = 12
)

type attempt struct {
	source            Source
	count             int
	next              int64
	stopped, recorded bool
}

// Observer chooses the next process whose end to read. It never starts, stops or
// settles a process: a lost read or an uncertain write is not asked for again in
// its lifetime.
type Observer struct {
	generation string
	attempts   map[Process]*attempt
	admitted   []Process
	cursor     Process
	preferNew  bool
}

// NewObserver observes the processes of one backend generation: only their
// owner retains the facts, and only for its lifetime.
func NewObserver(generation string) *Observer {
	return &Observer{generation: generation, attempts: map[Process]*attempt{}}
}

// TrustedStart reports whether entry is the start of a process whose end may be
// recorded: the read is clean, or the entry was written after its damage.
func (r Read) TrustedStart(entry Entry) bool {
	return entry.Kind == "computer_shell_start" && (r.Corrupt == 0 || r.Undamaged[entry.ID])
}

type processEnd struct {
	process Process
	source  Source
}

// unsettled are the started processes of this generation without a recorded end.
func (o *Observer) unsettled(entries []Entry, ended map[processEnd]bool) []Reference {
	var found []Reference
	seen := map[Process]bool{}
	for _, entry := range entries {
		if entry.Execution == nil || entry.Kind != "computer_shell_start" || entry.Outcome == "refused" ||
			entry.OperationRef == nil || entry.OperationRef.Owner != "computer.process" {
			continue
		}
		ref := *entry.OperationRef
		if ref.BackendGeneration == nil || *ref.BackendGeneration != o.generation {
			continue
		}
		key := Named(ref.BuildID, ref.RuntimeID, ref.OperationID)
		if ended[processEnd{key, Source(entry.Source)}] {
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		found = append(found, ref)
	}
	return found
}

func (o *Observer) forget(key Process) {
	delete(o.attempts, key)
	o.admitted = slices.DeleteFunc(o.admitted, func(each Process) bool { return each == key })
}

// evictable is the oldest attempt that may give up its slot: one whose read
// found nothing or never wrote. An uncertain one keeps its fence.
func (o *Observer) evictable() (Process, bool) {
	for _, key := range o.admitted {
		if !o.attempts[key].stopped {
			return key, true
		}
	}
	return Process{}, false
}

// Next admits one read of a whole snapshot, and reports false when none is due.
func (o *Observer) Next(entries []Entry, now int64) (Reference, bool) {
	ended := map[processEnd]bool{}
	for _, entry := range entries {
		if entry.Execution != nil && entry.Kind == "computer.process.terminal" && entry.OperationRef != nil {
			ref := entry.OperationRef
			ended[processEnd{Named(ref.BuildID, ref.RuntimeID, ref.OperationID), Source(entry.Source)}] = true
		}
	}
	// An end frees only the slot of the client whose write was confirmed.
	for _, key := range slices.Clone(o.admitted) {
		tried := o.attempts[key]
		if tried.recorded && ended[processEnd{key, tried.source}] {
			o.forget(key)
		}
	}
	candidates := o.unsettled(entries, ended)
	// Rotate, so that long-running processes do not hold every turn.
	previous := slices.IndexFunc(candidates, func(ref Reference) bool { return Named(ref.BuildID, ref.RuntimeID, ref.OperationID) == o.cursor })
	ordered := slices.Concat(candidates[previous+1:], candidates[:previous+1])
	_, evictable := o.evictable()
	var due, unseen *Reference
	for _, ref := range ordered {
		key := Named(ref.BuildID, ref.RuntimeID, ref.OperationID)
		tried := o.attempts[key]
		if tried != nil && !tried.stopped && tried.next <= now && due == nil {
			due = &ref
		}
		if tried == nil && unseen == nil && (len(o.attempts) < observerSlots || evictable) {
			unseen = &ref
		}
	}
	selected := due
	if (o.preferNew && unseen != nil) || selected == nil {
		selected = unseen
	}
	if selected == nil {
		return Reference{}, false
	}
	key := Named(selected.BuildID, selected.RuntimeID, selected.OperationID)
	tried := o.attempts[key]
	if tried == nil {
		if len(o.attempts) >= observerSlots {
			evict, ok := o.evictable()
			if !ok {
				return Reference{}, false
			}
			o.forget(evict)
		}
		tried = &attempt{}
		o.attempts[key], o.admitted = tried, append(o.admitted, key)
	}
	o.cursor, o.preferNew = key, !o.preferNew
	// A process may run for long, so it stays eligible with bounded backoff.
	tried.count = min(tried.count+1, observerSteps)
	tried.next = now + int64(tried.count)*observerStep.Milliseconds()
	return *selected, true
}

// Observed takes what came of the write of one read fact. Only a write that
// certainly did not start may be asked for again.
func (o *Observer) Observed(reference Reference, source Source, result string) {
	if tried := o.attempts[Named(reference.BuildID, reference.RuntimeID, reference.OperationID)]; tried != nil {
		if result != "unavailable" {
			tried.stopped = true
		}
		tried.source = source
		tried.recorded = result == "recorded" || result == "duplicate"
	}
}

// Lost fences a read whose answer was lost.
func (o *Observer) Lost(reference Reference) {
	if tried := o.attempts[Named(reference.BuildID, reference.RuntimeID, reference.OperationID)]; tried != nil {
		tried.stopped = true
	}
}
