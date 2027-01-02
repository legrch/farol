package continuity

import (
	"context"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// reconcile reconciles the connector's execution fence with the store. It fails
// only where the caller's end cut it off.
func (c *Capability) reconcile(ctx context.Context) (*session.Fence, error) {
	kept := func(code string) (*session.Fence, error) {
		return &session.Fence{
			Status: session.FenceKept,
			Code:   code,
		}, nil
	}
	tasks, err := c.deps.Tasks.ListTasks(ctx)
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
		attempts, err := c.deps.Tasks.ListAttempts(ctx, task.Binding)
		if err != nil {
			return kept(storeUnreadable)
		}
		// A prepared attempt never reached the page.
		attempts = slices.DeleteFunc(slices.Clone(attempts), func(a session.Attempt) bool { return a.Phase == session.Prepared })
		if len(attempts) == 0 {
			continue
		}
		current, err := c.deps.Store.FindSession(ctx, task.Binding)
		if err != nil {
			return kept(storeUnreadable)
		}
		for _, attempt := range attempts {
			unproven = append(unproven, unfinished{
				binding:   task.Binding,
				operation: attempt.OperationID,
				stored:    current,
			})
		}
	}
	var open []clientport.FencedSummary
	for _, one := range unproven {
		if !c.over(ctx, one) {
			open = append(open, clientport.FencedSummary{
				OperationID: one.operation,
				TaskID:      one.binding.TaskID,
			})
		}
	}
	// The caller's context ends a wait for the right to raise; what was raised
	// by then stays.
	if c.deps.Fences.Reconcile(ctx, open) != nil {
		if cut := ctx.Err(); cut != nil {
			return nil, cut
		}
		held := c.deps.Fences.Raise(ctx, clientport.RaiseParams{
			OperationID: sentinel.OperationID,
			TaskID:      sentinel.TaskID,
		}) == nil
		return &session.Fence{
			Status: session.FenceKept,
			Code:   fenceUnreconciled,
			Held:   held,
		}, nil
	}
	return &session.Fence{
		Status:     session.FenceReconciled,
		Unresolved: len(open),
	}, nil
}

const (
	taskUnreadable    = "CONTEXT_TASK_UNREADABLE"
	storeUnreadable   = "CONTEXT_STORE_UNREADABLE"
	fenceUnreconciled = "EXECUTION_FENCE_UNRECONCILED"
)

// sentinel is raised when not every required fence could be: it holds the
// connector closed until a later start reconciles.
var sentinel = clientport.FencedSummary{
	OperationID: "farol-fence-recovery-unreconciled",
	TaskID:      "farol-desktop",
}

// unfinished is a summary that may have left, with the session of its task when
// one is stored.
type unfinished struct {
	binding   session.Binding
	operation string
	stored    *session.Session
}

// over reports a send that is over, so that no fence is owed to it. One
// whose completed turn blocked the compaction is finished here, where a process
// left it before dropping the attempt. One whose result the session holds keeps
// its attempt until the compaction's retirement, give-up or task takes it.
func (c *Capability) over(ctx context.Context, one unfinished) bool {
	current := one.stored
	if current == nil {
		return false
	}
	switch current.SendEnd(one.operation) {
	case session.SendToConclude:
		ask, ok := current.SummaryAsk()
		return ok && c.concludeSummary(context.WithoutCancel(ctx), ask) == nil
	case session.SendReceived:
		return true
	}
	return false
}
