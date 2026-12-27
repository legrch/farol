package session

// What a start makes of the context store before any work is admitted: the
// connector's fence is brought in line with the summaries that may still be
// running, and each task is shown what the store holds. A store that cannot be
// read proves nothing, so every raised fence stays.

import (
	"cmp"
	"context"
	"regexp"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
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
	Tasks  repo.ContextTasks
	Store  repo.ContextStore
	Engine client.ContextEngine
	Fence  client.ContextFences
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

// Recover reconciles the connector's execution fence with the store. It fails
// only where the caller's end cut it off.
func Recover(ctx context.Context, deps RecoverDependencies, _ RecoverCommand) (*RecoverResult, error) {
	kept := func(code string) (*RecoverResult, error) {
		return &RecoverResult{Status: FenceKept, Code: code}, nil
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
		return &RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: held}, nil
	}
	return &RecoverResult{Status: FenceReconciled, Unresolved: len(open)}, nil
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
func concluded(ctx context.Context, deps RecoverDependencies, one unfinished) bool {
	current := one.stored
	if current == nil || current.Operation == nil || current.Operation.OperationID != one.operation {
		return false
	}
	if current.Phase == session.Blocked && current.BlockedCode != nil && turnOver(*current.BlockedCode) {
		ask, ok := summaryAsk(*current)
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

// RestoreCommand is what a start knows of the tasks: their ids, whether the
// registry was really read, and the model their contexts are bound to.
type RestoreCommand struct {
	Tasks   []string
	Loaded  bool
	ModelID string
}

// TaskView is what one restored task shows.
type TaskView struct {
	TaskID string
	View   View
}

// RestoreResult is what a start made of the context store. Views names every
// task with something to show; a task without one shows none.
type RestoreResult struct {
	Views []TaskView
	Swept []string
	Fence RecoverResult
}

// Restore runs before any work is admitted: it reads what each task shows,
// removes what closed tasks left, only when the registry was read, and then
// reconciles the fence with what is left, which takes down theirs. The caller's
// end leaves the rest to the next start, and nothing is recorded.
func (c *Continuity) Restore(ctx context.Context, cmd RestoreCommand) (*RestoreResult, error) {
	c.settleAll(ctx, cmd)
	result := &RestoreResult{}
	for _, task := range cmd.Tasks {
		if view, found := Shown(ctx, c.deps.Store, c.binding(task, cmd.ModelID)); found {
			result.Views = append(result.Views, TaskView{task, view})
		}
	}
	// A sweep that fails leaves its directories for the next start.
	swept, err := c.deps.Tasks.Sweep(ctx, session.Inventory{Loaded: cmd.Loaded, Tasks: cmd.Tasks},
		func(task string) session.Binding { return c.binding(task, cmd.ModelID) })
	if err == nil {
		result.Swept = swept.Deleted
	}
	fence, err := Recover(ctx, RecoverDependencies{
		Tasks: c.deps.Tasks, Store: c.deps.Store, Engine: c.deps.Engine, Fence: c.deps.Fences,
	}, RecoverCommand{})
	// What a cut off start read is not what the store holds.
	if err = cmp.Or(err, ctx.Err()); err != nil {
		return nil, err
	}
	result.Fence = *fence
	c.recorded(ctx, *fence)
	return result, nil
}

// settleAll settles what earlier processes left, before anything is read of it:
// the turn that asked ended with its process. A closed task's compaction is
// ended, so that the sweep can take its context. A start never sends.
func (c *Continuity) settleAll(ctx context.Context, cmd RestoreCommand) {
	tasks, err := c.deps.Tasks.Tasks(ctx)
	if err != nil {
		return
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		if !task.Readable {
			continue
		}
		if end, idle := c.idle(task.Binding.TaskID); idle {
			id := task.Binding.TaskID
			if cmd.Loaded && !slices.Contains(cmd.Tasks, id) && task.Binding == c.binding(id, cmd.ModelID) {
				c.closed(ctx, task.Binding)
			} else {
				c.settle(ctx, task.Binding)
			}
			end()
		}
	}
}

// closed ends what the compaction of a closed task left, before its context is
// deleted. No host is left to confirm or to be offered anything, and nothing is
// sent: one of which nothing was asked is taken back, one never confirmed is
// given up, and a confirmed one counts as retired. What cannot be ended is
// answered by the deletion.
func (c *Continuity) closed(ctx context.Context, binding session.Binding) {
	c.settle(ctx, binding)
	current, found, err := c.deps.Store.Load(ctx, binding)
	if err != nil || !found || current.Binding != binding || current.Operation == nil {
		return
	}
	cmd := CompactCommand{Binding: binding, Request: current.Operation.Request}
	switch {
	case current.Unconfirmed():
		_ = c.compaction.GiveUp(context.WithoutCancel(ctx), cmd)
	case confirmedByHost(current):
		_ = c.compaction.Retired(context.WithoutCancel(ctx), cmd)
	}
}

// confirmedByHost reports a compaction past its offer: the host holds it, and
// what is left of it is its retirement.
func confirmedByHost(s session.Session) bool {
	if s.Operation == nil {
		return false
	}
	if s.Phase == session.HostContextConfirmed || s.Phase == session.OldEpochRetired {
		return true
	}
	_, err := s.ResumeSourceRetirementCleanup()
	return err == nil && s.Phase != session.HandoffOffered
}

// recorded keeps what a start concluded, after the fence follows it. A record
// that cannot be written decides nothing.
func (c *Continuity) recorded(ctx context.Context, fence RecoverResult) {
	if c.deps.Records == nil {
		return
	}
	recovery := repo.Recovery{At: c.deps.Clock.Now(), Status: string(fence.Status), Code: fence.Code}
	switch {
	case fence.Status == FenceReconciled:
		recovery.Unresolved = &fence.Unresolved
	case fence.Code == fenceUnreconciled:
		recovery.Held = &fence.Held
	}
	_ = c.deps.Records.PutRecovery(context.WithoutCancel(ctx), recovery)
}

// DeleteCommand names a closed task.
type DeleteCommand struct{ TaskID, ModelID string }

// DeleteResult is empty.
type DeleteResult struct{}

// Delete removes the context of a closed task and then releases its fences: a
// task that is gone has no owner left to observe its summaries.
func (c *Continuity) Delete(ctx context.Context, cmd DeleteCommand) (*DeleteResult, error) {
	if !bounded(cmd.TaskID) {
		return nil, RequestInvalid
	}
	end, err := c.turn(ctx, cmd.TaskID)
	if err != nil {
		return nil, err
	}
	defer end()
	binding := c.binding(cmd.TaskID, cmd.ModelID)
	c.closed(ctx, binding)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Once begun it is finished: one that stops part way leaves a lease.
	if err := c.deps.Tasks.DeleteTask(context.WithoutCancel(ctx), binding); err != nil {
		return nil, err
	}
	_ = c.deps.Fences.Release(context.WithoutCancel(ctx), cmd.TaskID)
	return &DeleteResult{}, nil
}
