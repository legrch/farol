package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HandoffLease is one lease of a slot: when it ends, and what tells whether it
// still stands.
type HandoffLease struct {
	Deadline time.Time
	Current  func(context.Context) error
}

// HandoffSlot is one connector slot as a handoff call uses it: who asks over it
// and what it lets them do.
type HandoffSlot struct {
	// Client is fixed by the trusted host for the life of this slot.
	Client task.Client
	Access SlotAccess
}

// ProjectAccess says whether a party may work in the folder of a project.
type ProjectAccess interface {
	// AdmitProject returns an error without whole-folder read access. The boolean
	// says whether the live participant also covers execution in the selected
	// sandbox.
	AdmitProject(context.Context, publication.AgentProject) (bool, error)
}

// SlotAccess is what one connector slot answers: the right to its folders, a
// read lease, a write lease and whether its publication still names a task.
type SlotAccess interface {
	ProjectAccess
	LendRead(context.Context) (*HandoffLease, error)
	LendWrite(context.Context) (*HandoffLease, error)
	Published(context.Context) error
	// Stopped is asked with the context of a call. It answers what tells whether a
	// Stop stands against the connector that the call came over.
	Stopped(call context.Context) func(context.Context) bool
}
