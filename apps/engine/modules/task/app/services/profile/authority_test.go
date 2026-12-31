package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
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
			f.service.callers["op"] = func(context.Context) error { f.log("caller"); f.authority.run(); return refused }
			guarded := f.service.asking(&capability.HandoffGrant{Selection: fixtureSelection{binding: fixtureBinding()}, Authority: f.authority}, "task", "op")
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
