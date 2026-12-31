package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestMessageSteersTheNamedTurnOnce(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.status(id) // An observation in between must not cost the steering.
	for range 2 {
		out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || out.DispatchID != "op" || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
	}
	for _, wrong := range []MessageCommand{following(id, "", "other"), following(id, "op", ""), following("", "op", "other"), {OperationID: "other", TaskID: id, DispatchID: "op", Message: " "}} {
		if _, err := e.call(handofffixture.Allowed).Message(context.Background(), wrong); !errors.Is(err, task.ErrInvalid) || e.Codex.Sent() != 2 {
			t.Fatal(wrong, err)
		}
	}
	if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "stale", "other")); !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
		t.Fatal("stale dispatch", err)
	}
	if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "op")); !errors.Is(err, task.ErrConflict) {
		t.Fatal("the create's operation taken for a message", err)
	}
	for operation, want := range map[string]error{"other": task.ErrNotFound, "steer": task.ErrConflict} {
		if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following("t-000000000000000000000000", "op", operation)); !errors.Is(err, want) {
			t.Fatal(operation, err)
		}
	}
	e = e.restart()
	if _, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "later")); !errors.Is(err, task.ErrState) || e.Codex.Sent() != 2 || e.status(id).Capabilities.Message {
		t.Fatal("steered after a restart", err)
	}
}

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
				_, err = e.sending(caller).Message(context.Background(), command)
			} else {
				command := stopping(id, "op", "gone")
				_, err = e.sending(caller).Stop(context.Background(), command)
			}
			op, lookup := e.Store.Lookup(context.Background(), "gone")
			if lookup != nil {
				t.Fatal(lookup)
			}
			if stored = op != nil; stored {
				continue
			}
			if refusals++; !errors.Is(err, task.ErrState) || e.Codex.Sent() != 1 {
				t.Fatal(action, at, err)
			}
			if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
				t.Fatal(action, at, "the turn lost its control", s)
			}
			if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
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
					if op, err := e.Store.Lookup(context.Background(), "gone"); err != nil || op == nil {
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
						out, err := e.call(caller).Stop(context.Background(), command)
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					command := following(id, "op", operation)
					out, err := e.call(caller).Message(context.Background(), command)
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				told, err := ask(caller, "gone")
				op, lookup := e.Store.Lookup(context.Background(), "gone")
				if lookup != nil || op == nil || !op.Settled || op.Receipt.State == task.Uncertain {
					t.Fatal(action, lasting, at, op, lookup)
				}
				if err != nil && !errors.Is(err, task.ErrUnknown) || err == nil && told != op.Receipt || lasting && refused && err == nil {
					t.Fatal(action, lasting, at, "told", told, err)
				}
				known := op.Receipt.State == task.Known
				if known != (e.Codex.Sent() == 2) {
					t.Fatal(action, lasting, at, op.Receipt, e.Codex.Sent())
				}
				if seen[op.Receipt.Code] = true; known && action == task.Cancel {
					continue // An acknowledged stop is the last word.
				}
				if s := e.status(id); s.Row.Pending != "" || !s.Capabilities.Cancel || s.Capabilities.Message != (action == task.Message) {
					t.Fatal(action, lasting, at, op.Receipt, "the turn lost its control", s)
				}
				if again, err := ask(handofffixture.Allowed, "next"); err != nil || again.State != task.Known {
					t.Fatal(action, lasting, at, op.Receipt, "the turn takes no other one", again, err)
				}
			}
			if !seen[task.NotSent] || !seen["TASK_AUTHORITY_REFUSED"] || !seen[""] {
				t.Fatal(action, lasting, "never kept back at each point", seen)
			}
		}
	}
}
