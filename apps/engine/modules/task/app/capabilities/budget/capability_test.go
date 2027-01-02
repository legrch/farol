package budget

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestTaskSurfaceDeadlineIsAbsoluteAndEarlierParentKeepsReserve(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, parentBudget := range []time.Duration{time.Minute, 10 * time.Second} {
		parent, parentCancel := context.WithDeadline(context.Background(), now.Add(parentBudget))
		original := now.Add(29 * time.Second)
		// Seven seconds of prior work/queue time has already consumed the budget.
		budget := taskBudgetAt(now.Add(7 * time.Second))
		budgeted, err := budget.Effect(parent, strconv.FormatInt(original.UnixMilli(), 10))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := budgeted.Context, budgeted.Cancel
		want := original
		if parentBudget < 29*time.Second {
			want = now.Add(parentBudget)
		}
		actual, _ := ctx.Deadline()
		window := budget.Execution(ctx)
		execution, leave := window.Context, window.Cancel
		exec, _ := execution.Deadline()
		wantExecution := original.Add(-2 * time.Second)
		if now.Add(parentBudget).Before(wantExecution) {
			wantExecution = now.Add(parentBudget)
		}
		detached := budget.Execution(context.WithoutCancel(ctx))
		limit, _ := detached.Context.Deadline()
		detached.Cancel()
		if !actual.Equal(want) || !exec.Equal(wantExecution) || !limit.Equal(original.Add(-2*time.Second)) {
			t.Fatal("deadline was renewed or reserve lost", actual, exec, limit, want)
		}
		leave()
		cancel()
		parentCancel()
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := taskBudgetAt(now).Effect(parent, strconv.FormatInt(now.Add(29*time.Second).UnixMilli(), 10)); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("cancellation was reclassified as input refusal", err)
	}
}
