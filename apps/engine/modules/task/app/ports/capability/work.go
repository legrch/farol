package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// AgentReach finds the shared Codex server that a stop of a stored task is sent
// to. It grants nothing and starts nothing.
type AgentReach interface {
	// Reach answers a candidate of the binding with the proven program and the
	// socket, and nothing else filled in.
	Reach(context.Context, task.Binding) (publication.Candidate, error)
}

// AgentWork finds what an agent's stored work stands on.
type AgentWork interface {
	// Stored is the candidate for reading the task of a binding. Unless begin is
	// set, no Codex is started for it.
	Stored(ctx context.Context, binding task.Binding, begin bool) (publication.Candidate, error)
}

// Projects lists by root path, then by project ID. Partial says that more
// were left out only because the list is full.
type Projects struct {
	Candidates []publication.Candidate
	Partial    bool
}

// AgentProjects lists the projects of the running Codex that an agent may work
// in now.
type AgentProjects interface {
	Projects(context.Context) (Projects, error)
}
