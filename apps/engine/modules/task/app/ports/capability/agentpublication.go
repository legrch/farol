package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// AgentPublication is what Computer publishes for agents, read at the moment of
// the call whether or not a route is saved. Every answer is the caller's own
// copy. It is no permission: the caller asks the facts for their refusal and the
// approval peer for the folder. While there is no current publication it
// answers task.ErrUnavailable, or task.ErrUnknown for an owner in doubt.
type AgentPublication interface {
	Facts(context.Context) (publication.AgentFacts, error)
}
