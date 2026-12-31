package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// Guide uses the ordinary inspection and its record for each approved folder.
type Guide struct{ owner *Service }

func NewGuide(owner *Service) Guide { return Guide{owner} }

var _ capability.GuideFolder = Guide{}

// NewlyAdded identifies only the first follow-up of this exact addition.
func (g Guide) NewlyAdded(id string, generation uint64) bool {
	s := g.owner
	s.mu.lock()
	defer s.mu.unlock()
	if id == "" || id != s.addedID || generation != s.addedGeneration {
		return false
	}
	s.addedID = ""
	return true
}

func (g Guide) CheckGuide(ctx context.Context, step access.Step) capability.GuideOutcome {
	result, err := g.owner.Check(ctx, CheckCommand{WorkspaceID: step.WorkspaceID, CheckID: step.CheckID, Generation: step.Generation})
	if err != nil || result == nil {
		return capability.GuideOutcome{Status: "unknown"}
	}
	answer := capability.GuideOutcome{Status: "unknown", Code: result.Code}
	switch result.Status {
	case connector.RecordDone:
		answer.Status = "done"
		if result.Code != "" {
			answer.Status = "failed"
		}
	case connector.RecordRefused:
		answer.Status = "refused"
	}
	return answer
}
