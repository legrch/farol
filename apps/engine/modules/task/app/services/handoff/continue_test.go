package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestContinueStartsTheNextTurnAfterEveryEnd(t *testing.T) {
	for _, end := range []task.Lifecycle{task.Completed, task.Failed, task.Interrupted} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("op")
			if _, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "early"))); !errors.Is(err, task.ErrState) {
				t.Fatal("continued a running turn", err)
			}
			e.codex.end("op", end, "first result")
			if restarted {
				e = e.restart()
			}
			for range 2 {
				out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next")))
				if err != nil || out.Receipt.State != task.Known || out.DispatchID != "next" || e.codex.sent() != 2 {
					t.Fatal(end, restarted, out, err)
				}
			}
			if _, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "again"))); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
				t.Fatal("continued an old turn", err)
			}
			if out, err := For(e.Service, allowed).Message(context.Background(), following(id, "next", "steer")); err != nil || out.Receipt.State != task.Known {
				t.Fatal("the new turn takes no message", out, err)
			}
			first, err := For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
			if err != nil || !first.Retained || first.Lifecycle != end || first.Text != "first result" {
				t.Fatal("the first result was lost", first, err)
			}
		}
	}
}

// Another task took the folder since the turn ended.
func TestContinueDoesNotShareTheFolder(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "")
	e.created("second")
	if _, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 2 {
		t.Fatal("two workers in one folder", err)
	}
	e.codex.end("second", task.Completed, "")
	if out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("the other one has ended", out, err)
	}
}

// The caller goes after the grant was read and before anything is stored. That
// costs the task nothing, also when it is the first change of an engine run.
func TestARefusedContinueCanBeAskedAgain(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		e.codex.end("op", task.Completed, "")
		e.status(id)
		if restarted {
			e = e.restart()
		}
		stored := e.bytes()
		for range 2 {
			command, asked := ContinueCommand(following(id, "op", "gone")), 0
			caller := func(context.Context) error {
				if asked++; asked > 2 {
					return task.ErrState
				}
				return nil
			}
			if out, err := For(e.Service, caller).Continue(context.Background(), command); err == nil || errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
				t.Fatal(restarted, out, err)
			}
		}
		if out, err := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
			t.Fatal(restarted, "refused for good", out, err)
		}
	}
}
