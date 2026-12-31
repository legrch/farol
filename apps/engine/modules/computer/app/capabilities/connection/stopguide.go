package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// StopGuide stops the connector for a change of the folders.
func (s *Capability) StopGuide(ctx context.Context) capability.GuideOutcome {
	result := s.Stop(ctx, StopCommand{By: connectiondomain.Change})
	answer := guideAnswer(result.Outcome)
	answer.StopNumber = result.StopNumber
	return answer
}
