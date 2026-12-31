package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// current reads what the publication says to agents now. Facts that refuse agent
// work are that refusal, and nothing is read once the service is closed.
func (s *Service) current(ctx context.Context) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	if s.life.Err() != nil {
		return none, task.ErrUnavailable
	}
	facts, err := s.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	switch facts.Refusal() {
	case "":
		return facts, nil
	case task.ErrFullAccess.Error():
		return none, task.ErrFullAccess
	case task.ErrAgentWorkspace.Error():
		return none, task.ErrAgentWorkspace
	}
	return none, task.ErrUnavailable
}

// unmoved reports facts of the same host under the same approval.
func unmoved(start, now publication.AgentFacts) bool {
	return now.Host == start.Host && now.HostGeneration == start.HostGeneration && now.Grant.Generation == start.Grant.Generation
}
