package observation_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestAnEndedTaskIsAsItIsStoredAndAsksNoCodex(t *testing.T) {
	e := handofffixture.Start(t)
	granted := e.Grant
	before := &repo.Snapshot{Task: task.Task{ID: "task", Run: task.Run{Lifecycle: task.Completed}}}
	now, observed, err := e.Observation.Refresh(context.Background(), &granted, before)
	if now != before || !observed || err != nil || len(e.Clients) != 0 {
		t.Fatal(now, observed, err)
	}
}
