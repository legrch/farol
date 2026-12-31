package profile

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestEachPhysicalWriteChecksTheCallerEvenAfterTheFirstPassed(t *testing.T) {
	f := newHandoffFixture(t)
	err := f.boundary(t, task.Create, func(_ *fixtureRoute, _ *task.Intent) {
		dispatch := f.dispatch
		f.dispatch = func(ctx context.Context, intent task.Intent) error {
			if err := dispatch(ctx, intent); err != nil {
				t.Fatal(err)
			}
			if f.service.unsent(intent.TaskID, intent.OperationID) {
				t.Fatal("first write not recorded")
			}
			f.caller = task.ErrUnavailable
			return dispatch(ctx, intent)
		}
	})
	if err != task.ErrUnavailable || strings.Count(strings.Join(f.calls, " "), "sendable") != 1 {
		t.Fatal(err, f.calls)
	}
}

// The turn reports events after its effect has ended. They ask the grant, and
// nobody who is gone.
func TestTheAuthorityOfATurnOutlivesTheCallThatStartedIt(t *testing.T) {
	f := newHandoffFixture(t)
	var given peer.Authority
	handoff, err := NewHandoff(f.service, buildFunc(func(_ repo.SelectedJournal, _ clientport.ProfileClient, authority peer.Authority, _ bool) (capability.HandoffTurn, error) {
		given = authority
		return handoffTurn{f: f}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.handoff = handoff
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		f.caller = task.ErrState
		if err := given.Recheck(ctx, fixtureBinding()); err != task.ErrState {
			t.Error("the caller of a running effect is not asked", err)
		}
		return task.Receipt{State: task.Known}, nil
	}
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := given.Recheck(context.Background(), fixtureBinding()); err != nil {
		t.Fatal("an ended effect still asks its caller", err)
	}
	if err := given.(authority).caller(context.Background()); err != task.ErrUnavailable {
		t.Fatal("the write boundary takes an ended effect", err)
	}
	f.authority.recheck = task.ErrIdentity
	if err := given.Recheck(context.Background(), fixtureBinding()); err != task.ErrIdentity {
		t.Fatal("a withdrawn grant holds", err)
	}
}
