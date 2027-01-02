package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// HandoffRun is the run of the handoff as its services use it.
type HandoffRun interface {
	// Enter counts a call in, unless the end of the handoff began.
	Enter(effect bool) (leave func(), err error)
	// Open answers what one opened lifetime serves the handoff with. The first
	// call opens it, every call hears the same.
	Open() (*HandoffParts, error)
	// Ending says that the end of the handoff began.
	Ending() bool
}

// HandoffParts are the ports of one profile lifetime. Origin is that lifetime's.
type HandoffParts struct {
	Origin   codex.ProfileOrigin
	Journal  ProfileJournal
	Lifetime Profile
	// Access says what a party may be told and change now.
	Access HandoffAccess
	// Observation looks at a stored task.
	Observation HandoffObservation
	// Projects lists what an agent may be started in now.
	Projects AgentProjects
	// Effects admits, stores and sends a change.
	Effects HandoffEffects
}

// HandoffOpener opens the ports for the first call of a run.
type HandoffOpener interface {
	Open(launched func()) (HandoffParts, error)
}

// HandoffOwner ends within ctx what one owner of the run has under way. An owner
// that this run never asked for anything answers all the same.
type HandoffOwner interface {
	Close(ctx context.Context) error
}

// HandoffLifetime retires the profile and joins the run's calls.
type HandoffLifetime interface {
	// Retire ends what was opened, asks join whether every call returned,
	// and releases the scratch.
	Retire(ctx context.Context, join func(context.Context) bool) error
}
