package effect_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestARefusedTaskOffersNothingToGoOnWith(t *testing.T) {
	e := start(t)
	granted := e.Grant
	found := &repoport.Snapshot{Task: restored(t, task.Stored{
		ID:      "task",
		Binding: granted.Selection.Binding(),
		Run:     task.Run{Lifecycle: task.Refused},
	})}
	if offered := e.Effects.Offered(context.Background(), capabilityport.OfferedParams{
		Grant: &granted,
		Found: found,
	}); offered.Supports(task.Continue) || offered.Supports(task.Message) || offered.Supports(task.Cancel) {
		t.Fatal(offered)
	}
}
