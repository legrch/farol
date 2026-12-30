package continuity

import (
	"cmp"
	"context"
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// RestoreCommand is what a start knows of the tasks: their ids, whether the
// registry was really read, and the model their contexts are bound to.
type RestoreCommand struct {
	Tasks   []string
	Loaded  bool
	ModelID string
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
	live := session.Inventory{Loaded: cmd.Loaded, Tasks: cmd.Tasks}
	bindingFor := func(task string) session.Binding { return c.binding(task, cmd.ModelID) }
	c.settleAll(ctx, live, bindingFor)
	result := &RestoreResult{}
	for _, task := range cmd.Tasks {
		if view, found := shown(ctx, c.deps.Store, bindingFor(task)); found {
			result.Views = append(result.Views, TaskView{task, view})
		}
	}
	// A sweep that fails leaves its directories for the next start.
	swept, err := c.deps.Tasks.Sweep(ctx, live, bindingFor)
	if err == nil {
		result.Swept = swept.Deleted
	}
	fence, err := reconcile(ctx, recoverDependencies{
		Tasks: c.deps.Tasks, Store: c.deps.Store, Engine: c.deps.Engine, Fence: c.deps.Fences,
	})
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
func (c *Continuity) settleAll(ctx context.Context, live session.Inventory, bindingFor func(string) session.Binding) {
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
			if live.Closed(task, bindingFor) {
				c.closed(ctx, task.Binding)
			} else {
				c.settle(ctx, task.Binding)
			}
			end()
		}
	}
}

// recorded keeps what a start concluded, after the fence follows it. A record
// that cannot be written decides nothing.
func (c *Continuity) recorded(ctx context.Context, fence RecoverResult) {
	if c.deps.Records == nil {
		return
	}
	recovery := repo.Recovery{At: c.deps.Clock.Now(), Status: string(fence.Status), Code: fence.Code}
	switch {
	case fence.Status == fenceReconciled:
		recovery.Unresolved = &fence.Unresolved
	case fence.Code == fenceUnreconciled:
		recovery.Held = &fence.Held
	}
	_ = c.deps.Records.PutRecovery(context.WithoutCancel(ctx), recovery)
}

const stateUnreadable = "CONTEXT_STATE_UNREADABLE"

// TaskView is what one restored task shows.
type TaskView struct {
	TaskID string
	View   View
}

// View is what a task shows of its context. An empty Source is none.
type View struct {
	Epoch  int64
	Phase  session.Phase
	Source session.Source
	Code   string
}

// viewOf is the view of a session.
func viewOf(s session.Session) View {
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

// shown reads what one task shows. A store that cannot be read is shown as
// blocked, never as nothing; a task without a stored session shows none.
func shown(ctx context.Context, store repo.ContextStore, binding session.Binding) (View, bool) {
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
	return viewOf(current), true
}
