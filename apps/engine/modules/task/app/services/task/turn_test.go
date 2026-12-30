package task

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func TestBuildNeedsTheOriginalClientAndResumesNothing(t *testing.T) {
	original := &struct{ client.ProfileClient }{}
	turns := Turns{Fingerprint: intent.Fingerprint, Progress: providerclient.NewProgress, Budget: budget.New(time.Now, context.WithDeadline)}
	for name, build := range map[string]func() (capability.HandoffTurn, error){
		"no client": func() (capability.HandoffTurn, error) { return turns.Build(nil, nil, nil, false) },
		"no budget": func() (capability.HandoffTurn, error) {
			return Turns{}.Build(nil, original, nil, false)
		},
		"no route": func() (capability.HandoffTurn, error) { return turns.Build(nil, original, nil, true) },
	} {
		if built, err := build(); built != nil || err == nil {
			t.Fatal(name, built, err)
		}
	}
	if receipt, err := (turn{}).Apply(context.Background(), capability.HandoffEffect{Action: task.Resume}); err != task.ErrUnsupported || receipt != (task.Receipt{}) {
		t.Fatal(receipt, err)
	}
}
