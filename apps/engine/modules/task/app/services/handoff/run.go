package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// RunDependencies are what one engine run composes the owner's front from.
type RunDependencies struct {
	Run capability.HandoffRun
	// Ways are for the owner's own operations over the same lifetime.
	Ways   capability.HandoffOwners
	Budget capability.Budget
	Clock  clock.Clock
}

// Run serves the owner's calls of one engine run. A nil one serves nothing.
type Run struct {
	run    capability.HandoffRun
	owned  func() (ownedTasks, error)
	budget capability.Budget
}

// NewRun is nil without the owner's operations.
func NewRun(d RunDependencies) *Run {
	if d.Run == nil || d.Ways == nil || d.Budget == nil || d.Clock == nil {
		return nil
	}
	return &Run{run: d.Run, budget: d.Budget, owned: func() (ownedTasks, error) {
		parts, err := d.Run.Open()
		if err != nil {
			return nil, err
		}
		return newOwner(parts, d.Clock, d.Ways)
	}}
}

// ownedTasks are the operations of one lifetime for its owner.
type ownedTasks interface {
	List(context.Context) ([]OwnedRow, error)
	Release(context.Context, ReleaseCommand) (*ReleaseResult, error)
	Stop(context.Context, OwnerStop) (*StopResult, error)
}
