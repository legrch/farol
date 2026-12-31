package capability

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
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
	Journal  repo.ProfileJournal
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
