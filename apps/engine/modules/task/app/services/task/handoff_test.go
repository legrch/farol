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

// seeing is a client that can do all a turn asks of it.
type seeing struct {
	client.ProfileClient
	client.Provider
	client.TurnFinder
}

func (seeing) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	return client.Observation{}, nil
}

// blind cannot look for the turn of a lost start.
type blind struct {
	client.ProfileClient
	client.Provider
}

func (blind) Observe(context.Context, task.Binding, task.Reference) (client.Observation, error) {
	return client.Observation{}, nil
}

func TestBuildNeedsTheOriginalClientAndResumesNothing(t *testing.T) {
	turns := Turns{Fingerprint: intent.Fingerprint, Progress: providerclient.NewProgress, Budget: budget.New(time.Now, context.WithDeadline)}
	for name, build := range map[string]func() (capability.HandoffTurn, error){
		"a client that cannot read a turn": func() (capability.HandoffTurn, error) {
			return turns.Build(nil, &struct{ client.ProfileClient }{}, nil, false)
		},
		"a client that cannot find a lost turn": func() (capability.HandoffTurn, error) {
			return turns.Build(nil, blind{}, nil, false)
		},
		"no budget": func() (capability.HandoffTurn, error) {
			return Turns{}.Build(nil, seeing{}, nil, false)
		},
		"no route": func() (capability.HandoffTurn, error) { return turns.Build(nil, seeing{}, nil, true) },
	} {
		if built, err := build(); built != nil || err == nil {
			t.Fatal(name, built, err)
		}
	}
	if receipt, err := (turn{}).Apply(context.Background(), capability.HandoffEffect{Action: task.Resume}); err != task.ErrUnsupported || receipt != (task.Receipt{}) {
		t.Fatal(receipt, err)
	}
}
