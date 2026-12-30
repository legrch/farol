package continuity

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// reconcile reconciles the connector's execution fence with the store. It fails
// only where the caller's end cut it off.
func reconcile(ctx context.Context, deps recoverDependencies) (*RecoverResult, error) {
	kept := func(code string) (*RecoverResult, error) {
		return &RecoverResult{Status: fenceKept, Code: code}, nil
	}
	tasks, err := deps.Tasks.Tasks(ctx)
	if err != nil {
		return kept(storeUnreadable)
	}
	// Everything is read before anything is concluded: a start that cannot
	// read it all changes nothing.
	var unproven []unfinished
	for _, task := range tasks {
		// A session is stored before anything is asked.
		if task.Unstored {
			continue
		}
		if !task.Readable {
			return kept(taskUnreadable)
		}
		attempts, err := deps.Tasks.Attempts(ctx, task.Binding)
		if err != nil {
			return kept(storeUnreadable)
		}
		// A prepared attempt never reached the page.
		attempts = slices.DeleteFunc(slices.Clone(attempts), func(a session.Attempt) bool { return a.Phase == session.Prepared })
		if len(attempts) == 0 {
			continue
		}
		current, found, err := deps.Store.Load(ctx, task.Binding)
		if err != nil {
			return kept(storeUnreadable)
		}
		for _, attempt := range attempts {
			one := unfinished{binding: task.Binding, operation: attempt.OperationID}
			if found {
				one.stored = &current
			}
			unproven = append(unproven, one)
		}
	}
	var open []client.FencedSummary
	for _, one := range unproven {
		if !concluded(ctx, deps, one) {
			open = append(open, client.FencedSummary{OperationID: one.operation, TaskID: one.binding.TaskID})
		}
	}
	// The caller's context ends a wait for the right to raise; what was raised
	// by then stays.
	if deps.Fence.Reconcile(ctx, open) != nil {
		if cut := ctx.Err(); cut != nil {
			return nil, cut
		}
		held := deps.Fence.Raise(ctx, sentinel.OperationID, sentinel.TaskID) == nil
		return &RecoverResult{Status: fenceKept, Code: fenceUnreconciled, Held: held}, nil
	}
	return &RecoverResult{Status: fenceReconciled, Unresolved: len(open)}, nil
}

// FenceStatus says whether the fence now follows the store.
type FenceStatus string

const (
	fenceReconciled FenceStatus = "reconciled"
	fenceKept       FenceStatus = "kept"
	// No fence record stood, and the store was not read.
	fenceUntouched FenceStatus = "untouched"

	taskUnreadable    = "CONTEXT_TASK_UNREADABLE"
	storeUnreadable   = "CONTEXT_STORE_UNREADABLE"
	fenceUnreconciled = "EXECUTION_FENCE_UNRECONCILED"
)

// sentinel is raised when not every required fence could be: it holds the
// connector closed until a later start reconciles.
var sentinel = client.FencedSummary{OperationID: "farol-fence-recovery-unreconciled", TaskID: "farol-desktop"}

// recoverDependencies are what the fence recovery reads and writes.
type recoverDependencies struct {
	Tasks  repo.ContextTasks
	Store  repo.ContextStore
	Engine client.ContextEngine
	Fence  client.ContextFences
}

// RecoverResult says what the recovery concluded. Unresolved counts the fences
// of a reconciled start. Held says of an unreconciled fence whether the
// sentinel could be raised; when not, nothing holds the connector closed.
type RecoverResult struct {
	Status     FenceStatus
	Code       string
	Unresolved int
	Held       bool
}

// unfinished is a summary that may have left, with the session of its task when
// one is stored.
type unfinished struct {
	binding   session.Binding
	operation string
	stored    *session.Session
}

// concluded reports a send that is over, so that no fence is owed to it. One
// whose completed turn blocked the compaction is finished here, where a process
// left it before dropping the attempt. One whose result the session holds keeps
// its attempt until the compaction's retirement, give-up or task takes it.
func concluded(ctx context.Context, deps recoverDependencies, one unfinished) bool {
	current := one.stored
	if current == nil || current.Operation == nil || current.Operation.OperationID != one.operation {
		return false
	}
	if current.Phase == session.Blocked && current.BlockedCode != nil && turnOver(*current.BlockedCode) {
		ask, ok := current.SummaryAsk()
		return ok && deps.Engine.Conclude(context.WithoutCancel(ctx), ask) == nil
	}
	return current.Operation.SummaryDispatch == session.ResultReceived
}

// turnOver says of the code a session is blocked with that only a completed
// turn gives it: nothing of that summary is still running.
func turnOver(code string) bool {
	switch code {
	case session.ContentInvalid.Error(), session.ContentOversized.Error(), session.QuestionsOverflow.Error(),
		"SUMMARY_CHECKPOINT_REFUSED", "SUMMARY_SOURCE_CURSOR_MISSING", "CONTEXT_SUMMARY_CLEANUP_FAILED":
		return true
	}
	return false
}
