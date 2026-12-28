package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// patient waits for its turn in the execution part of a call only: whoever is
// inside may wait for Codex and hear of no Stop of this caller's connector.
type patient struct {
	capability.HandoffLifetime
	budget capability.Budget
}

// Patient is lifetime for calls of a connector.
func Patient(lifetime capability.HandoffLifetime, budget capability.Budget) capability.HandoffLifetime {
	return patient{lifetime, budget}
}

func (p patient) Hold(ctx context.Context) (func(), error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	return p.HandoffLifetime.Hold(execution)
}
