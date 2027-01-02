package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestMessageSteersTheNamedTurnOnce(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.status(id) // An observation in between must not cost the steering.
	for range 2 {
		out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || out.DispatchID != "op" || e.Codex.Sent() != 2 {
			t.Fatal(out, err)
		}
	}
	for _, wrong := range []SendMessageCommand{following(id, "", "other"), following(id, "op", ""), following("", "op", "other"), {
		OperationID: "other",
		TaskID:      id,
		DispatchID:  "op",
		Message:     " ",
	}} {
		if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), wrong); !errors.Is(err, domain.ErrInvalid) || e.Codex.Sent() != 2 {
			t.Fatal(wrong, err)
		}
	}
	if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "stale", "other")); !errors.Is(err, domain.ErrDispatch) || e.Codex.Sent() != 2 {
		t.Fatal("stale dispatch", err)
	}
	if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "op")); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("the create's operation taken for a message", err)
	}
	for operation, want := range map[string]error{
		"other": domain.ErrNotFound,
		"steer": domain.ErrConflict,
	} {
		if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following("t-000000000000000000000000", "op", operation)); !errors.Is(err, want) {
			t.Fatal(operation, err)
		}
	}
	e = e.restart()
	if _, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "later")); !errors.Is(err, domain.ErrState) || e.Codex.Sent() != 2 || e.status(id).Capabilities.Message {
		t.Fatal("steered after a restart", err)
	}
}

// The caller fails one question before its message or stop is stored. Another call
// is another caller, and the turn keeps its steering.
func TestAControlRefusedBeforeItWasStoredCostsTheTurnNothing(t *testing.T) {
	// Two are asked by the service, the others where the intent is stored. There a
	// stop that was refused is tried once more, and its caller asked again.
	for action, least := range map[task.Action]int{
		task.Message: 3,
		task.Cancel:  2,
	} {
		refusals := 0
		for at, stored := 0, false; !stored; at++ {
			e := start(t)
			id := e.created("op")
			asked := 0
			caller := func(context.Context) error {
				if asked++; asked == at+1 {
					return domain.ErrState
				}
				return nil
			}
			var err error
			if action == task.Message {
				command := following(id, "op", "gone")
				_, err = e.sending(caller).SendMessage(context.Background(), command)
			} else {
				command := stopping(id, "op", "gone")
				_, err = e.sending(caller).StopHandoff(context.Background(), command)
			}
			op, lookup := e.Store.FindOperation(context.Background(), "gone")
			if lookup != nil {
				t.Fatal(lookup)
			}
			if stored = op != nil; stored {
				continue
			}
			if refusals++; !errors.Is(err, domain.ErrState) || e.Codex.Sent() != 1 {
				t.Fatal(action, at, err)
			}
			if s := e.status(id); !s.Capabilities.Message || !s.Capabilities.Cancel {
				t.Fatal(action, at, "the turn lost its control", s)
			}
			if out, err := e.call(handofffixture.Allowed).SendMessage(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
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
					if op, err := e.Store.FindOperation(context.Background(), "gone"); err != nil || op == nil {
						return err
					}
					if asked++; asked == at+1 || lasting && asked > at {
						refused = true
						return domain.ErrUnavailable
					}
					return nil
				}
				ask := func(caller func(context.Context) error, operation string) (task.Receipt, error) {
					if action == task.Cancel {
						command := stopping(id, "op", operation)
						out, err := e.call(caller).StopHandoff(context.Background(), command)
						if err != nil {
							return task.Receipt{}, err
						}
						return out.Receipt, nil
					}
					command := following(id, "op", operation)
					out, err := e.call(caller).SendMessage(context.Background(), command)
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
				told, err := ask(caller, "gone")
				op, lookup := e.Store.FindOperation(context.Background(), "gone")
				if lookup != nil || op == nil || !op.Settled || op.Receipt.State == task.Uncertain {
					t.Fatal(action, lasting, at, op, lookup)
				}
				if err != nil && !errors.Is(err, domain.ErrUnknown) || err == nil && told != op.Receipt || lasting && refused && err == nil {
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

// A turn that writes is not steered, continued or stopped over a saved read-only
// route of its binding by a participant who may only read its folder.
func TestAReadOnlyRouteGivesNoControlWithoutWriteAccess(t *testing.T) {
	e, ctx := start(t), context.Background()
	id := e.created("op")
	e.Grant.Sandbox = "read-only"
	writes := false
	// Full commands, with write access on other folders only until it is given.
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		return publication.AgentAccess{
			Commands: "full",
			Allowed:  true,
			Read:     true,
			Write:    writes || q.Root != "/fixture/project",
		}.Covers(q.Sandbox), nil
	}
	service := e.call(handofffixture.Allowed)
	message := func(dispatch, operation string) error {
		_, err := service.SendMessage(ctx, SendMessageCommand{
			OperationID:    operation,
			TaskID:         id,
			DispatchID:     dispatch,
			Message:        "and this",
			DeadlineMillis: deadline(),
		})
		return err
	}
	next := func(operation string) error {
		_, err := service.ContinueHandoff(ctx, ContinueHandoffCommand{
			OperationID:    operation,
			TaskID:         id,
			DispatchID:     "op",
			Message:        "go on",
			DeadlineMillis: deadline(),
		})
		return err
	}
	stop := func(dispatch, operation string) error {
		_, err := service.StopHandoff(ctx, StopHandoffCommand{
			OperationID:    operation,
			TaskID:         id,
			DispatchID:     dispatch,
			DeadlineMillis: deadline(),
		})
		return err
	}
	refused := func(name string, call func() error) {
		t.Helper()
		stored, sent := e.Bytes(), e.Codex.Sent()
		if err := call(); !errors.Is(err, domain.ErrUnsupported) || e.Codex.Sent() != sent || !bytes.Equal(stored, e.Bytes()) {
			t.Fatal(name, err, e.Codex.Sent())
		}
		if offered := e.status(id).Capabilities; offered != (task.Capabilities{}) {
			t.Fatal(name, "offered", offered)
		}
	}
	refused("message", func() error { return message("op", "steer") })
	refused("stop", func() error { return stop("op", "halt") })
	e.Codex.End("op", task.Completed, "")
	refused("continue", func() error { return next("next") })
	writes = true
	if offered := e.status(id).Capabilities; !offered.Continue {
		t.Fatal("offered", offered)
	}
	if err := next("next"); err != nil {
		t.Fatal(err)
	}
	if offered := e.status(id).Capabilities; !offered.Message || !offered.Cancel {
		t.Fatal("offered", offered)
	}
	if err := message("next", "steer"); err != nil {
		t.Fatal(err)
	}
	if err := stop("next", "halt"); err != nil {
		t.Fatal(err)
	}
}
