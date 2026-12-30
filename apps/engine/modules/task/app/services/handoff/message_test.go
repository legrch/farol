package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestMessageSteersTheNamedTurnOnce(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.status(id) // An observation in between must not cost the steering.
	for range 2 {
		out, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || out.DispatchID != "op" || e.codex.sent() != 2 {
			t.Fatal(out, err)
		}
	}
	for _, wrong := range []MessageCommand{following(id, "", "other"), following(id, "op", ""), following("", "op", "other"), {OperationID: "other", TaskID: id, DispatchID: "op", Message: " "}} {
		if _, err := forCaller(e.Service, allowed).Message(context.Background(), wrong); !errors.Is(err, task.ErrInvalid) || e.codex.sent() != 2 {
			t.Fatal(wrong, err)
		}
	}
	if _, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "stale", "other")); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
		t.Fatal("stale dispatch", err)
	}
	if _, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "op")); !errors.Is(err, task.ErrConflict) {
		t.Fatal("the create's operation taken for a message", err)
	}
	for operation, want := range map[string]error{"other": task.ErrNotFound, "steer": task.ErrConflict} {
		if _, err := forCaller(e.Service, allowed).Message(context.Background(), following("t-000000000000000000000000", "op", operation)); !errors.Is(err, want) {
			t.Fatal(operation, err)
		}
	}
	e = e.restart()
	if _, err := forCaller(e.Service, allowed).Message(context.Background(), following(id, "op", "later")); !errors.Is(err, task.ErrState) || e.codex.sent() != 2 || e.status(id).Capabilities.Message {
		t.Fatal("steered after a restart", err)
	}
}
