package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReadBindsOneRunAndReplacesALostClientOnce(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	read := func(answer error, times int) {
		t.Helper()
		calls := 0
		err := f.profile.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			calls++
			return answer
		})
		if err != answer || calls != times {
			t.Fatal(err, calls)
		}
	}
	read(nil, 1)
	read(task.ErrConflict, 1)
	if len(f.opened) != 1 || f.effects[0] || f.dispatch(ctx, task.Intent{}) != task.ErrUnsupported {
		t.Fatal("read client replaced or able to dispatch")
	}
	scope.Turn.TurnID = "another"
	read(nil, 1)
	scope = f.scope("other")
	read(nil, 1)
	scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	read(nil, 1)
	// Only a client that was there before may have lost its connection.
	read(task.ErrUnknown, 2)
	if len(f.opened) != 5 || len(f.retained(t).Clients) != 0 {
		t.Fatal("client crossed runs or grants", len(f.opened))
	}
	for _, client := range f.opened {
		if client.closes != 1 {
			t.Fatal("client not retired once")
		}
	}
	read(task.ErrUnknown, 1)
	if len(f.opened) != 6 {
		t.Fatal("lost client reused")
	}
}
