package effect_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// The caller goes for good while Codex starts the turn. It is told nothing, but the
// start is stored as known, so the next caller steers the turn.
func TestAStartWhoseCallerGoesOnceItWasSentStaysKnown(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		e, gone := start(t), false
		id := e.TaskID("op")
		if action == task.Continue {
			id = e.Created("before")
			e.Codex.End("before", task.Completed, "")
		}
		e.Codex.Began = func() { gone = true }
		caller := func(context.Context) error {
			if gone {
				return task.ErrUnavailable
			}
			return nil
		}
		var err error
		if action == task.Create {
			command := creating("op")
			_, err = e.call(caller).Create(context.Background(), command)
		} else {
			command := following(id, "before", "op")
			_, err = e.call(caller).Continue(context.Background(), command)
		}
		if !gone || !errors.Is(err, task.ErrUnknown) {
			t.Fatal(action, "told", err)
		}
		if op, err := e.Store.Lookup(context.Background(), "op"); err != nil || op == nil || op.Receipt.State != task.Known || op.Receipt.Reference.TurnID == "" {
			t.Fatal(action, "stored", op, err)
		}
		if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
			t.Fatal(action, "the turn takes no message", out, err)
		}
	}
}

// occupied is a lifetime another call never leaves.
type occupied struct {
	capability.HandoffLifetime
	entered chan struct{}
}

func (o occupied) Hold(ctx context.Context) (func(), error) {
	close(o.entered)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// The wait for the turnstile is part of the execution of the call, and no Stop
// leaves the call itself.
func TestAWaitForATurnEndsWithTheExecutionAndLeavesItsCall(t *testing.T) {
	over, waited, inside := make(chan struct{}), make(chan error, 1), make(chan struct{})
	ctx := budget.Ending(t.Context(), over)
	e := start(t)
	e.Served.HandoffLifetime = occupied{e.Served.HandoffLifetime, inside}
	go func() {
		_, err := e.call(handofffixture.Allowed).Create(ctx, creating("op"))
		waited <- err
	}()
	<-inside
	select {
	case err := <-waited:
		t.Fatal("the wait ended by itself", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(over)
	select {
	case err := <-waited:
		if err != task.ErrUnavailable || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived the Stop")
	}
}
