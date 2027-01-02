package observation_test

import (
	"context"
	"testing"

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
	now, observed, err := e.Observation.Refresh(context.Background(), &granted, before)
	if now != before || !observed || err != nil || len(e.Clients) != 0 {
		t.Fatal(now, observed, err)
	}
}
