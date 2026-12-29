// Package registry is the one owner of the live tasks, the ChatGPT tabs. It
// holds the committed state in memory and applies one change at a time: the
// domain gives the next state, the repository stores it, and only then is it
// the state the service answers with. Nothing touches the disk before Open, and
// from Open to Close the service is the one owner of the stored tasks.
package registry

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// Gate serializes. Production supplies a mutex.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are a Service's ports.
type Dependencies struct {
	After func(time.Duration, func()) func() bool
	// Repository and Lease are both absent in a run that has no state directory.
	Repository repo.Registry
	Lease      client.Lease
	Clock      client.Clock
	IDs        client.IDs
	Log        client.Log
	// Gate is held by one change from its check to its commit, its lease and its
	// save included, so that changes do not overlap and Drain waits for the
	// running one. The lease does not wait long for another holder.
	Gate Gate
	// Contexts is what is kept of the tasks' conversations. Without it none is
	// recovered or removed.
	Contexts client.Contexts
}

// Service owns the live tasks of one run. Its gate guards all of its fields.
type Service struct {
	parts Dependencies
	timer func() bool
	debt  map[string][]registry.Report
	steps uint64
	// held is the ownership of the stored tasks, from Open to Close.
	held  repo.Owned
	state registry.Registry
	// stored is what the file holds, nil while there is none.
	stored                           *registry.Stored
	opened, fenced, draining, closed bool
	// whole says that the file held the tasks when it was opened. One that was
	// never written may stand for a lost one, and what this run adds to it does
	// not make it name the tasks of earlier ones.
	whole bool
	// tickets has the latest Cancel of each task. They are never stored.
	tickets map[string]issued
	// contexts is the recoveries and removals of contexts under way.
	contexts *contextWork
}

// issued is a Cancel's ticket under the name the caller holds it by.
type issued struct {
	name   string
	ticket registry.Ticket
}

// New is inert.
func New(parts Dependencies) *Service {
	return &Service{parts: parts, debt: map[string][]registry.Report{}, tickets: map[string]issued{}, contexts: newContextWork()}
}

// Task is a live task with its stored conversation address, which the next run
// needs to open the task again.
type Task struct {
	registry.Live
	ConversationURL string
}

// State is every live task in its published order.
type State struct {
	Pending     bool
	Unconfirmed bool
	Revision    uint64
	Tasks       []Task
}

// Change is what one change leaves: the revision, and the task it was about,
// absent once that task is closed.
type Change struct {
	Pending  bool
	Revision uint64
	Task     *Task
}

func (s *Service) view() State {
	state := s.state
	live, stored := state.Live(), state.Stored().Tasks
	tasks := make([]Task, len(live))
	for i := range live {
		if len(s.debt[live[i].ID]) > 0 {
			live[i].Lifecycle = registry.Unknown
		}
		tasks[i] = Task{Live: live[i], ConversationURL: stored[i].ConversationURL}
	}
	return State{Pending: len(s.debt) > 0, Unconfirmed: s.fenced, Revision: state.Revision() + s.steps, Tasks: tasks}
}

func changed(state State, id string) Change {
	result := Change{Revision: state.Revision}
	for _, task := range state.Tasks {
		if task.ID == id {
			result.Task = &task
		}
	}
	return result
}
