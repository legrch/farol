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
