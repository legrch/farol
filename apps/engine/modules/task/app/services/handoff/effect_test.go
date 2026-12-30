package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The caller fails one question before its message or stop is stored. Another call
// is another caller, and the turn keeps its steering.
func TestAControlRefusedBeforeItWasStoredCostsTheTurnNothing(t *testing.T) {
	// Two are asked by the service, the others where the intent is stored. There a
	// stop that was refused is tried once more, and its caller asked again.
	for action, least := range map[task.Action]int{task.Message: 3, task.Cancel: 2} {
		refusals := 0
		for at, stored := 0, false; !stored; at++ {
			e := start(t)
			id := e.created("op")
			asked := 0
			caller := func(context.Context) error {
				if asked++; asked == at+1 {
					return task.ErrState
				}
				return nil
			}
			var err error
			if action == task.Message {
				command := following(id, "op", "gone")
				_, err = forCaller(e.Service, caller).Message(context.Background(), command)
			} else {
				command := stopping(id, "op", "gone")
				_, err = forCaller(e.Service, caller).Stop(context.Background(), command)
			}
			op, lookup := e.store.Lookup(context.Background(), "gone")
			if lookup != nil {
				t.Fatal(lookup)
			}
			if stored = op != nil; stored {
				continue
			}
			if refusals++; !errors.Is(err, task.ErrState) || e.codex.sent() != 1 {
				t.Fatal(action, at, err)
			}
			if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
				t.Fatal(action, at, "the turn lost its control", s)
			}
			if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
				t.Fatal(action, at, "the next message is refused", out, err)
			}
		}
		if refusals < least {
			t.Fatal(action, "never refused late", refusals)
		}
	}
}

// The caller goes once its message or stop is stored, for one question or for good.
// Either way the turn runs on: it takes another message after a message, and after
// a stop that was not sent another stop.
func TestAControlWhoseCallerGoesOnceItIsStoredCostsTheTurnNothing(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		for _, lasting := range []bool{false, true} {
			seen := map[string]bool{}
			for at, refused := 0, true; refused; at++ {
				e := start(t)
				id := e.created("op")
				asked := 0
				refused = false
				caller := func(context.Context) error {
					if op, err := e.store.Lookup(context.Background(), "gone"); err != nil || op == nil {
						return err
					}
					if asked++; asked == at+1 || lasting && asked > at {
						refused = true
						return task.ErrUnavailable
					}
					return nil
				}
				ask := func(caller func(context.Context) error, operation string) (task.Receipt, error) {
					if action == task.Cancel {
						command := stopping(id, "op", operation)
						out, err := forCaller(e.Service, caller).Stop(context.Background(), command)
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					command := following(id, "op", operation)
					out, err := forCaller(e.Service, caller).Message(context.Background(), command)
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				told, err := ask(caller, "gone")
				op, lookup := e.store.Lookup(context.Background(), "gone")
				if lookup != nil || op == nil || !op.Settled || op.Receipt.State == task.Uncertain {
					t.Fatal(action, lasting, at, op, lookup)
				}
				if err != nil && !errors.Is(err, task.ErrUnknown) || err == nil && told != op.Receipt || lasting && refused && err == nil {
					t.Fatal(action, lasting, at, "told", told, err)
				}
				known := op.Receipt.State == task.Known
				if known != (e.codex.sent() == 2) {
					t.Fatal(action, lasting, at, op.Receipt, e.codex.sent())
				}
				if seen[op.Receipt.Code] = true; known && action == task.Cancel {
					continue // An acknowledged stop is the last word.
				}
				if s := e.status(id); s.Row.Pending != "" || !s.Capabilities.Cancel || s.Capabilities.Message != (action == task.Message) {
					t.Fatal(action, lasting, at, op.Receipt, "the turn lost its control", s)
				}
				if again, err := ask(allowed, "next"); err != nil || again.State != task.Known {
					t.Fatal(action, lasting, at, op.Receipt, "the turn takes no other one", again, err)
				}
			}
			if !seen[task.NotSent] || !seen["TASK_AUTHORITY_REFUSED"] || !seen[""] {
				t.Fatal(action, lasting, "never kept back at each point", seen)
			}
		}
	}
}

// The caller goes for good while Codex starts the turn. It is told nothing, but the
// start is stored as known, so the next caller steers the turn.
func TestAStartWhoseCallerGoesOnceItWasSentStaysKnown(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		e, gone := start(t), false
		id := e.taskID("op")
		if action == task.Continue {
			id = e.created("before")
			e.codex.end("before", task.Completed, "")
		}
		e.codex.began = func() { gone = true }
		caller := func(context.Context) error {
			if gone {
				return task.ErrUnavailable
			}
			return nil
		}
		var err error
		if action == task.Create {
			command := creating("op")
			_, err = forCaller(e.Service, caller).Create(context.Background(), command)
		} else {
			command := ContinueCommand(following(id, "before", "op"))
			_, err = forCaller(e.Service, caller).Continue(context.Background(), command)
		}
		if !gone || !errors.Is(err, task.ErrUnknown) {
			t.Fatal(action, "told", err)
		}
		if op, err := e.store.Lookup(context.Background(), "op"); err != nil || op == nil || op.Receipt.State != task.Known || op.Receipt.Reference.TurnID == "" {
			t.Fatal(action, "stored", op, err)
		}
		if out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
			t.Fatal(action, "the turn takes no message", out, err)
		}
	}
}
