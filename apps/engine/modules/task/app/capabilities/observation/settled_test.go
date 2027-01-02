package observation_test

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// What cannot be learned leaves the row as it was stored, and fails no read.
func TestAPendingOperationThatIsNotFoundLeavesTheRowAsStored(t *testing.T) {
	e := handofffixture.Start(t)
	granted, stored := e.Grant, e.Bytes()
	before := &repoport.Snapshot{
		Task: restored(t, task.Stored{
			ID:      "task",
			Binding: granted.Selection.Binding(),
			Run:     task.Run{Lifecycle: task.Unknown},
		}),
		Pending: "never",
	}
	now, observed, err := e.Observation.Refresh(context.Background(), &granted, before)
	if now != before || observed || err != nil || len(e.Clients) != 0 || string(stored) != string(e.Bytes()) {
		t.Fatal(now, observed, err)
	}
}
