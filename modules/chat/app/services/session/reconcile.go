package session

// What a start makes of the context store before any work is admitted: the
// connector's fence is brought in line with the summaries that may still be
// running, and each task is shown what the store holds. A store that cannot be
// read proves nothing, so every raised fence stays.

import (
	"context"
	"regexp"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/session"
)

// FenceStatus says whether the fence now follows the store.
type FenceStatus string

const (
	FenceReconciled FenceStatus = "reconciled"
	FenceKept       FenceStatus = "kept"

	taskUnreadable    = "CONTEXT_TASK_UNREADABLE"
	storeUnreadable   = "CONTEXT_STORE_UNREADABLE"
	stateUnreadable   = "CONTEXT_STATE_UNREADABLE"
	fenceUnreconciled = "EXECUTION_FENCE_UNRECONCILED"
)

// sentinel is raised when not every required fence could be: it holds the
// connector closed until a later start reconciles.
var sentinel = client.FencedSummary{OperationID: "farol-fence-recovery-unreconciled", TaskID: "farol-desktop"}

// RecoverDependencies are what the fence recovery reads and writes.
type RecoverDependencies struct {
	Tasks repo.ContextTasks
	Fence client.ContextFences
}

// RecoverCommand is empty: the store is the truth.
type RecoverCommand struct{}

// RecoverResult says what the recovery concluded. Unresolved counts the fences
// of a reconciled start. Held says of an unreconciled fence whether the
// sentinel could be raised; when not, nothing holds the connector closed.
type RecoverResult struct {
	Status     FenceStatus
	Code       string
	Unresolved int
	Held       bool
}

// Recover reconciles the connector's execution fence with the store.
func Recover(ctx context.Context, deps RecoverDependencies, _ RecoverCommand) (*RecoverResult, error) {
	kept := func(code string) (*RecoverResult, error) {
		return &RecoverResult{Status: FenceKept, Code: code}, nil
	}
	tasks, err := deps.Tasks.Tasks(ctx)
	if err != nil {
		return kept(storeUnreadable)
	}
	var open []client.FencedSummary
	for _, task := range tasks {
		if !task.Readable {
			return kept(taskUnreadable)
		}
		attempts, err := deps.Tasks.Attempts(ctx, task.Binding)
		if err != nil {
			return kept(storeUnreadable)
		}
		for _, attempt := range attempts {
			// A prepared attempt never reached the page.
			if attempt.Phase != session.Prepared {
				open = append(open, client.FencedSummary{OperationID: attempt.OperationID, TaskID: task.Binding.TaskID})
			}
		}
	}
	ctx = context.WithoutCancel(ctx)
	if deps.Fence.Reconcile(ctx, open) != nil {
		held := deps.Fence.Raise(ctx, sentinel.OperationID, sentinel.TaskID) == nil
		return &RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: held}, nil
	}
	return &RecoverResult{Status: FenceReconciled, Unresolved: len(open)}, nil
}

// View is what a task shows of its context. An empty Source is none.
type View struct {
	Epoch  int64
	Phase  session.Phase
	Source session.Source
	Code   string
}

// ViewOf is the view of a session.
func ViewOf(s session.Session) View {
	view := View{Epoch: s.Epoch, Phase: s.Phase}
	switch {
	case s.Operation != nil:
		view.Source = s.Operation.Source
	case s.LastCompletedRequest != nil:
		view.Source = s.LastCompletedRequest.Source
	}
	if (s.Phase == session.Blocked || s.Phase == session.OutcomeUnknown) && s.BlockedCode != nil {
		view.Code = *s.BlockedCode
	}
	return view
}

var contextCode = regexp.MustCompile(`^CONTEXT_[A-Z_]+$`)

// Shown reads what one task shows. A store that cannot be read is shown as
// blocked, never as nothing; a task without a stored session shows none.
func Shown(ctx context.Context, store repo.ContextStore, binding session.Binding) (View, bool) {
	current, found, err := store.Load(ctx, binding)
	if err != nil {
		code := err.Error()
		if !contextCode.MatchString(code) {
			code = stateUnreadable
		}
		return View{Epoch: 1, Phase: session.Blocked, Code: code}, true
	}
	if !found {
		return View{}, false
	}
	return ViewOf(current), true
}
