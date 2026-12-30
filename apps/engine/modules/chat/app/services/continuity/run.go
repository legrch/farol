package continuity

// The recovery of one launch: what a start makes of the context store is done
// once, here, and what it concluded is kept for as long as the engine runs. A
// launch over which no fence record stands leaves the store as it is.

import "context"

// fenceUntouched: no fence record stood, and the store was not read.
const fenceUntouched FenceStatus = "untouched"

// RunCommand is what the caller knows of the tasks: their ids, and whether the
// registry was really read.
type RunCommand struct {
	Tasks  []string
	Loaded bool
}

// RunResult says what the caller's tasks now show. Restored: each task shows its
// view in Views, or none. A Code: the store could not be restored, and a task
// that shows a context shows it blocked with that code. Neither: nothing
// changes.
type RunResult struct {
	Restored bool
	Code     string
	Views    []TaskView
}

// Run recovers once. A recovery that failed, or that its caller's end cut off,
// concludes nothing; only the cut off one may be run again.
func (r *Service) Run(ctx context.Context, cmd RunCommand) (*RunResult, error) {
	if r == nil {
		return nil, errNoStore
	}
	select {
	case r.turn <- struct{}{}:
		defer func() { <-r.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.attempted {
		return &RunResult{}, nil
	}
	// Records that cannot be listed count as standing.
	if standing, err := r.fences.Standing(ctx); err == nil && !standing {
		r.conclude(RecoverResult{Status: fenceUntouched})
		return &RunResult{}, nil
	}
	restored, err := r.contexts.Restore(ctx, RestoreCommand{Tasks: cmd.Tasks, Loaded: cmd.Loaded, ModelID: storedModel})
	// What a cut off restore concluded is not what the store holds.
	if cut := ctx.Err(); cut != nil {
		return nil, cut
	}
	if err != nil {
		r.attempted = true
		return &RunResult{Code: stateUnreadable}, nil
	}
	r.conclude(restored.Fence)
	return &RunResult{Restored: true, Views: restored.Views}, nil
}

func (r *Service) conclude(fence RecoverResult) {
	r.attempted, r.fence = true, fence
	// A start that kept the fence as it was may not have raised every missing
	// record. Without the sentinel, those that stand are then all that sends the
	// next launch into the store.
	r.fences.follow = fence.Status != FenceKept || fence.Held
	close(r.concluded)
}
