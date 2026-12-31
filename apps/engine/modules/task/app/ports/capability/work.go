package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// AgentWork finds what an agent's stored work stands on.
type AgentWork interface {
	// Stored is the candidate for reading the task of a binding. Unless begin is
	// set, no Codex is started for it.
	Stored(ctx context.Context, binding task.Binding, begin bool) (publication.Candidate, error)
}
