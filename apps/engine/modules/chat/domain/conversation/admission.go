package conversation

import (
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// accountDefault is what a new task asks for until a page says otherwise.
const accountDefault = "Account default"

// AdmitOwner admits the task the owner asks for, with identities the caller made
// and the first label no live task has.
func (r Registry) AdmitOwner(id, session, turn string) (Registry, error) {
	const prefix = "ChatGPT task "
	ordinal := 1
	for slices.ContainsFunc(r.entries, func(e entry) bool { return e.task.Label == prefix+strconv.Itoa(ordinal) }) {
		ordinal++
	}
	return r.admit(Tab{
		ID:             id,
		SessionID:      session,
		TurnID:         turn,
		Label:          prefix + strconv.Itoa(ordinal),
		RequestedModel: accountDefault,
		RequestedMode:  accountDefault,
		Lifecycle:      Idle,
	})
}

// The limit is checked before the identities, so a full registry answers with
// the limit whatever it is asked.
func (r Registry) admit(task Tab) (Registry, error) {
	task, err := task.normalized()
	if err != nil {
		return r, err
	}
	if len(r.entries) >= Capacity {
		return r, domain.ErrCapacity
	}
	if taken(r.entries, task) {
		return r, domain.ErrDuplicate
	}
	next := Registry{
		revision: r.revision + 1,
		entries:  append(slices.Clone(r.entries), entry{task: task}),
	}
	return r.advance(next)
}

// taken compares each identity with its own kind only: one task may spell one
// value in two of them.
func taken(entries []entry, task Tab) bool {
	return slices.ContainsFunc(entries, func(e entry) bool {
		return e.task.ID == task.ID || e.task.SessionID == task.SessionID || e.task.TurnID == task.TurnID
	})
}
