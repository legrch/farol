// Package registry holds the rules of the live tasks, the ChatGPT tabs: their
// identity and limit, their turns and Cancel, and their restore, as pure values.
// Nothing calls it yet: the stored file and the service that owns this state
// move to Go in later changes.
package registry

import "slices"

// Capacity is the number of tasks that can be live. Every task counts, an
// unknown or completed one included, and none is ever evicted.
const Capacity = 5

// Stored is what the live-task file holds. It has no turn: a turn belongs to the
// run that submitted it.
type Stored struct {
	Revision uint64
	Tasks    []Task
}

// Live is a task as this run publishes it: without the conversation URL, which
// is only stored, and with the turn, which is only published.
type Live struct {
	ID, SessionID, TurnID         string
	Label                         string
	RequestedModel, ObservedModel string
	RequestedMode, ObservedMode   string
	HasComputer, Pinned           bool
	Lifecycle                     Lifecycle
	Agent                         AgentSummary
	Context                       ContextSummary
	TurnInFlight                  bool
}

// entry holds only comparable values, so a copy of the slice shares nothing.
type entry struct {
	task     Task
	inFlight bool
	turn     turn
}

// Registry is one state, and its zero value is the empty one. A transition
// never changes the state it is called on: it returns the next one, or that
// same one with its refusal, so the owner can write the next state before it
// takes it.
type Registry struct {
	revision uint64
	entries  []entry
}

// Revision is the published order of the states: it takes one step per real
// change and never goes down.
func (r Registry) Revision() uint64 { return r.revision }

// Stored is the state to write.
func (r Registry) Stored() Stored {
	tasks := make([]Task, len(r.entries))
	for i, e := range r.entries {
		tasks[i] = e.task
	}
	return Stored{Revision: r.revision, Tasks: tasks}
}

// Live lists the tasks in their published order.
func (r Registry) Live() []Live {
	tasks := make([]Live, len(r.entries))
	for i, e := range r.entries {
		tasks[i] = e.live()
	}
	return tasks
}

// Task returns one live task.
func (r Registry) Task(id string) (Live, bool) {
	i := r.find(id)
	if i < 0 {
		return Live{}, false
	}
	return r.entries[i].live(), true
}

func (e entry) live() Live {
	t := e.task
	return Live{
		ID: t.ID, SessionID: t.SessionID, TurnID: t.TurnID, Label: t.Label,
		RequestedModel: t.RequestedModel, ObservedModel: t.ObservedModel,
		RequestedMode: t.RequestedMode, ObservedMode: t.ObservedMode,
		HasComputer: t.HasComputer, Pinned: t.Pinned, Lifecycle: t.Lifecycle,
		Agent: t.Agent, Context: t.Context, TurnInFlight: e.inFlight,
	}
}

func (r Registry) find(id string) int {
	return slices.IndexFunc(r.entries, func(e entry) bool { return e.task.ID == id })
}

// change edits a copy of one task. The edit returns the number of real changes
// it made to the published task, each of which is one revision step.
func (r Registry) change(id string, edit func(*entry) (uint64, error)) (Registry, error) {
	i := r.find(id)
	if i < 0 {
		return r, ErrMissing
	}
	e := r.entries[i]
	steps, err := edit(&e)
	if err != nil {
		return r, err
	}
	next := Registry{revision: r.revision + steps, entries: slices.Clone(r.entries)}
	next.entries[i] = e
	return r.advance(next)
}

// advance refuses a state whose revision a reader could not hold exactly.
func (r Registry) advance(next Registry) (Registry, error) {
	if next.revision > maxInteger {
		return r, ErrRevision
	}
	return next, nil
}
