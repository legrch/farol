package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// StopGuide stops the connector for a change of the folders.
func (s *Capability) StopGuide(ctx context.Context) capabilityport.GuideOutcome {
	result := s.Stop(ctx, StopCommand{By: connection.Change})
	answer := guideAnswer(result.Outcome)
	answer.StopNumber = result.StopNumber
	return answer
}
