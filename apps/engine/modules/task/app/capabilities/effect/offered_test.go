package effect_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAnEndedTaskWithoutAReferenceOffersNothingToGoOnWith(t *testing.T) {
	e := start(t)
	granted := e.Grant
	found := &repo.Snapshot{Task: task.Task{ID: "task", Run: task.Run{Lifecycle: task.Completed}}}
	if offered := e.Effects.Offered(context.Background(), &granted, found); offered.Supports(task.Continue) || offered.Supports(task.Message) || offered.Supports(task.Cancel) {
		t.Fatal(offered)
	}
}
