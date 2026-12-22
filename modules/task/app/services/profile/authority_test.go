package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestAuthorityIsWithdrawnAroundEveryDelegatedCall(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(authority) error{
		"resolve": func(a authority) error {
			b, err := a.Resolve(ctx, port.Selection{})
			if err != nil && b != (task.Binding{}) {
				return errors.New("withdrawn resolution disclosed a binding")
			}
			return err
		},
		"recheck": func(a authority) error { return a.Recheck(ctx, fixtureBinding()) },
		"parent":  func(a authority) error { return a.RecheckParent(ctx, task.Parent{}) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.authority.resolvedValue = fixtureBinding()
			guarded := authority{profile: f.service, delegate: f.authority, parent: &fixtureParent{f}}
			if err := call(guarded); err != nil {
				t.Fatal(err)
			}
			broken := errors.New("broken")
			f.authority.resolve, f.authority.recheck, f.authority.parent = broken, broken, broken
			if err := call(guarded); err != broken {
				t.Fatal("delegate refusal replaced", err)
			}
			f.authority.resolve, f.authority.recheck, f.authority.parent = nil, nil, nil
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
