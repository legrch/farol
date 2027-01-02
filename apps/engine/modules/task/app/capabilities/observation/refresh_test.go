package observation_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestAnEndedTaskIsAsItIsStoredAndAsksNoCodex(t *testing.T) {
	e := handofffixture.Start(t)
	granted := e.Grant
	before := &repoport.Snapshot{Task: restored(t, task.Stored{
		ID:      "task",
		Binding: granted.Selection.Binding(),
		Run: task.Run{
			Lifecycle:  task.Completed,
			DispatchID: "dispatch",
			Reference: task.Reference{
				ThreadID: "thread",
				TurnID:   "turn",
			},
		},
	})}
	refreshed, err := e.Observation.Refresh(context.Background(), capabilityport.RefreshParams{
		Grant:  &granted,
		Before: before,
	})
	now, observed := refreshed.Snapshot, refreshed.Observed
	if now != before || !observed || err != nil || len(e.Clients) != 0 {
		t.Fatal(now, observed, err)
	}
}
