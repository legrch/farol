package session

// The recovery of one launch: what a start makes of the context store is done
// once, here, and what it concluded is kept for as long as the engine runs. A
// launch over which no fence record stands leaves the store as it is.

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// The names under which earlier versions stored contexts. They are part of the
// key of every stored context: a changed one loses it.
const (
	StoredOwner   = "owner-desktop"
	StoredProfile = "profile-isolated-farol"
	storedModel   = "chatgpt"
)

// FenceUntouched: no fence record stood, and the store was not read.
const FenceUntouched FenceStatus = "untouched"

// errNoStore: the launch has no state directory, so no context store.
var errNoStore = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")

// Contexts is what the recovery asks of the continuity over the store.
type Contexts interface {
	Restore(context.Context, RestoreCommand) (*RestoreResult, error)
	Delete(context.Context, DeleteCommand) (*DeleteResult, error)
}

// Recovery is the recovery of one launch. A nil one is of a launch that has no
// store: it recovers nothing and concludes nothing.
type Recovery struct {
	fences   client.ContextFences
	contexts Contexts

	// turn is held over the one recovery and over each removal: a recovery that
	// read a context before its removal would raise a fence nobody lowers.
	turn      chan struct{}
	attempted bool
	// fence is written once, before concluded is closed; a connector start
	// reads it while a recovery may still run.
	fence     RecoverResult
	concluded chan struct{}
}

// NewRecovery recovers contexts where the records of fences ask for it.
func NewRecovery(fences client.ContextFences, contexts Contexts) *Recovery {
	return &Recovery{fences: fences, contexts: contexts, turn: make(chan struct{}, 1), concluded: make(chan struct{})}
}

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
func (r *Recovery) Run(ctx context.Context, cmd RunCommand) (*RunResult, error) {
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
		r.conclude(RecoverResult{Status: FenceUntouched})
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

func (r *Recovery) conclude(fence RecoverResult) {
	r.attempted, r.fence = true, fence
	close(r.concluded)
}

// ForgetCommand names a task that is gone.
type ForgetCommand struct{ TaskID string }

// ForgetResult is empty.
type ForgetResult struct{}

// Forget removes the context of a task that is gone, whether or not the recovery
// read the store.
func (r *Recovery) Forget(ctx context.Context, cmd ForgetCommand) (*ForgetResult, error) {
	if r == nil {
		return nil, errNoStore
	}
	select {
	case r.turn <- struct{}{}:
		defer func() { <-r.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if _, err := r.contexts.Delete(ctx, DeleteCommand{TaskID: cmd.TaskID, ModelID: storedModel}); err != nil {
		return nil, err
	}
	return &ForgetResult{}, nil
}

// ConcludedQuery asks what the recovery concluded of the fence.
type ConcludedQuery struct{}

// ConcludedResult has no Fence while nothing is concluded.
type ConcludedResult struct{ Fence *RecoverResult }

// Concluded answers without waiting for a recovery under way.
func (r *Recovery) Concluded(ConcludedQuery) ConcludedResult {
	if r == nil {
		return ConcludedResult{}
	}
	select {
	case <-r.concluded:
		fence := r.fence
		return ConcludedResult{Fence: &fence}
	default:
		return ConcludedResult{}
	}
}
