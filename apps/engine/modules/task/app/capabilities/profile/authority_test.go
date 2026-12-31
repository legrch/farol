package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAuthorityIsWithdrawnAroundEveryDelegatedCall(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(authority) error{
		"resolve": func(a authority) error {
			b, err := a.Resolve(ctx, task.Selection{})
			if err != nil && b != (task.Binding{}) {
				return errors.New("withdrawn resolution disclosed a binding")
			}
			return err
		},
		"recheck": func(a authority) error { return a.Recheck(ctx, fixtureBinding()) },
		"caller":  func(a authority) error { return a.caller(ctx) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.authority.resolvedValue = fixtureBinding()
			var refused error
			f.profile.callers["op"] = func(context.Context) error { f.log("caller"); f.authority.run(); return refused }
			guarded := f.profile.asking(&capability.HandoffGrant{Selection: fixtureSelection{binding: fixtureBinding()}, Authority: f.authority}, "task", "op")
			if err := call(guarded); err != nil {
				t.Fatal(err)
			}
			broken := errors.New("broken")
			f.authority.resolve, f.authority.recheck, refused = broken, broken, broken
			if err := call(guarded); err != broken {
				t.Fatal("delegate refusal replaced", err)
			}
			f.authority.resolve, f.authority.recheck, refused = nil, nil, nil
			f.authority.after = func() { f.closed.Store(true) }
			if err := call(guarded); err != task.ErrUnavailable {
				t.Fatal("late close ignored", err)
			}
			f.calls = nil
			if err := call(guarded); err != task.ErrUnavailable || len(f.calls) != 0 {
				t.Fatal("closed lifetime reached the delegate", err, f.calls)
			}
		})
	}
}

// The turn reports events after its effect has ended. They ask the grant, and
// nobody who is gone.
func TestTheAuthorityOfATurnOutlivesTheCallThatStartedIt(t *testing.T) {
	f := newHandoffFixture(t)
	var given peer.Authority
	f.build = func(_ repo.SelectedJournal, _ clientport.ProfileClient, authority peer.Authority, _ bool) (capability.HandoffTurn, error) {
		given = authority
		return handoffTurn{f: f}, nil
	}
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
