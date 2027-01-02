package budget

import (
	"context"
	"strconv"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestALeaseOnlyShortensTheExecution(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	b := taskBudgetAt(now)
	budgeted, err := b.Effect(context.Background(), strconv.FormatInt(now.Add(29*time.Second).UnixMilli(), 10))
	if err != nil {
		t.Fatal(err)
	}
	total, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	for lease, want := range map[time.Duration]time.Duration{
		15 * time.Second: 13 * time.Second,
		time.Minute:      27 * time.Second,
	} {
		leased := b.Until(total, now.Add(lease))
		// The settlement of an effect outlives its call, and so does this limit.
		window := b.Execution(context.WithoutCancel(leased))
		execution, leave := window.Context, window.Cancel
		if end, _ := execution.Deadline(); !end.Equal(now.Add(want)) {
			t.Fatal(lease, end)
		}
		leave()
		if end, _ := leased.Deadline(); !end.Equal(now.Add(29 * time.Second)) {
			t.Fatal("the time to settle moved", end)
		}
	}
	// Stored when the lease is nearly over: nothing is sent, and that is known.
	late := b.Until(total, now.Add(time.Second))
	receipt, err := b.Provider(&taskBudgetProviderTest{}).DispatchObserved(late, clientport.DispatchObservedParams{
		Dispatch: clientport.Dispatch{},
		Progress: nil,
		Record:   nil,
	})
	if err != nil || receipt.State != task.Rejected || receipt.Code != "TASK_REQUEST_DEADLINE_EXPIRED" {
		t.Fatal(receipt, err)
	}
}
