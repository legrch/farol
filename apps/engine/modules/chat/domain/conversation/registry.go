// The registry holds the rules of the live ChatGPT tabs: their
// identity and limit, their Cancel and their restore, as pure values.
// The service that owns this state and the file it is stored in are built over
// these values.
package conversation

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Capacity is the number of tasks that can be live. Every task counts, an
// unknown or completed one included, and none is ever evicted.
const Capacity = 5

// Stored is what the live-task file holds.
type Stored struct {
	Revision uint64
	Tasks    []Tab
}

// Live is a task as this run publishes it: without the conversation URL, which
// is only stored.
type Live struct {
	ID             string
	SessionID      string
	TurnID         string
	Label          string
	RequestedModel string
	ObservedModel  string
	RequestedMode  string
	ObservedMode   string
	HasComputer    bool
	Pinned         bool
	Lifecycle      Lifecycle
	Agent          AgentSummary
	Context        ContextSummary
}

// entry holds only comparable values, so a copy of the slice shares nothing.
type entry struct {
	task Tab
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
	tasks := make([]Tab, len(r.entries))
	for i, e := range r.entries {
		tasks[i] = e.task
	}
	return Stored{
		Revision: r.revision,
		Tasks:    tasks,
	}
}

// Live lists the tasks in their published order.
func (r Registry) Live() []Live {
	tasks := make([]Live, len(r.entries))
	for i, e := range r.entries {
		tasks[i] = e.live()
	}
	return tasks
}

// Tab returns one live task.
func (r Registry) Tab(id string) (Live, bool) {
	i := r.find(id)
	if i < 0 {
		return Live{}, false
	}
	return r.entries[i].live(), true
}

func (e entry) live() Live {
	t := e.task
	return Live{
		ID:             t.ID,
		SessionID:      t.SessionID,
		TurnID:         t.TurnID,
		Label:          t.Label,
		RequestedModel: t.RequestedModel,
		ObservedModel:  t.ObservedModel,
		RequestedMode:  t.RequestedMode,
		ObservedMode:   t.ObservedMode,
		HasComputer:    t.HasComputer,
		Pinned:         t.Pinned,
		Lifecycle:      t.Lifecycle,
		Agent:          t.Agent,
		Context:        t.Context,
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
		return r, domain.ErrConversationMissing
	}
	e := r.entries[i]
	steps, err := edit(&e)
	if err != nil {
		return r, err
	}
	next := Registry{
		revision: r.revision + steps,
		entries:  slices.Clone(r.entries),
	}
	next.entries[i] = e
	return r.advance(next)
}

// advance refuses a state whose revision a reader could not hold exactly.
func (r Registry) advance(next Registry) (Registry, error) {
	if next.revision > maxInteger {
		return r, domain.ErrRevision
	}
	return next, nil
}

// move sets the lifecycle and reports the revision steps it took.
func (e *entry) move(to Lifecycle) uint64 {
	if e.task.Lifecycle == to {
		return 0
	}
	e.task.Lifecycle = to
	return 1
}
