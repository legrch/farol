package registry

import (
	"slices"
	"strconv"
)

// accountDefault is what a new task asks for until a page says otherwise.
const accountDefault = "Account default"

// AdmitOwner admits the task the owner asks for, with identities the caller
// made.
func (r Registry) AdmitOwner(id, session, turn string) (Registry, error) {
	return r.admit(r.fresh(Task{ID: id, SessionID: session, TurnID: turn, Lifecycle: Idle}, "ChatGPT task "))
}

// AdmitThread admits the task of a Codex host thread's first turn. The thread is
// both its task and its session identity, and the turn is already running.
func (r Registry) AdmitThread(thread, turn string) (Registry, error) {
	return r.admit(r.fresh(Task{ID: thread, SessionID: thread, TurnID: turn, Lifecycle: Running}, "Codex task "))
}

// fresh completes a new task with the first label no live task has.
func (r Registry) fresh(t Task, prefix string) Task {
	ordinal := 1
	for slices.ContainsFunc(r.entries, func(e entry) bool { return e.task.Label == prefix+strconv.Itoa(ordinal) }) {
		ordinal++
	}
	t.Label = prefix + strconv.Itoa(ordinal)
	t.RequestedModel, t.RequestedMode = accountDefault, accountDefault
	return t
}

// The limit is checked before the identities, so a full registry answers with
// the limit whatever it is asked.
func (r Registry) admit(task Task) (Registry, error) {
	task, err := task.normalized()
	if err != nil {
		return r, err
	}
	if len(r.entries) >= Capacity {
		return r, ErrCapacity
	}
	if taken(r.entries, task) {
		return r, ErrDuplicate
	}
	next := Registry{revision: r.revision + 1, entries: append(slices.Clone(r.entries), entry{task: task})}
	return r.advance(next)
}

// taken compares each identity with its own kind only: one task may spell one
// value in two of them.
func taken(entries []entry, task Task) bool {
	return slices.ContainsFunc(entries, func(e entry) bool {
		return e.task.ID == task.ID || e.task.SessionID == task.SessionID || e.task.TurnID == task.TurnID
	})
}
