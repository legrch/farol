package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestContinueStartsTheNextTurnAfterEveryEnd(t *testing.T) {
	for _, end := range []task.Lifecycle{task.Completed, task.Failed, task.Interrupted} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("op")
			if _, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "early"))); !errors.Is(err, task.ErrState) {
				t.Fatal("continued a running turn", err)
			}
			e.Codex.End("op", end, "first result")
			if restarted {
				e = e.restart()
			}
			for range 2 {
				out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next")))
				if err != nil || out.Receipt.State != task.Known || out.DispatchID != "next" || e.Codex.Sent() != 2 {
					t.Fatal(end, restarted, out, err)
				}
			}
			if _, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "again"))); !errors.Is(err, task.ErrDispatch) || e.Codex.Sent() != 2 {
				t.Fatal("continued an old turn", err)
			}
			if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "next", "steer")); err != nil || out.Receipt.State != task.Known {
				t.Fatal("the new turn takes no message", out, err)
			}
			first, err := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
			if err != nil || !first.Retained || first.Lifecycle != end || first.Text != "first result" {
				t.Fatal("the first result was lost", first, err)
			}
		}
	}
}

func TestStaleAcknowledgementCannotGiveTheThirdRunTheFirstAnswer(t *testing.T) {
	ctx := context.Background()
	e := start(t)
	id := e.created("first")
	e.Codex.End("first", task.Completed, "first answer")
	if out, err := e.call(handofffixture.Allowed).Continue(ctx, ContinueCommand(following(id, "first", "second"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	e.Codex.End("second", task.Completed, "second answer")
	second := e.status(id)
	// The acknowledgement names the first turn and the post-launch history
	// check fails. The new turn has no message ID to prove it on recovery.
	e.Codex.Stale, e.Codex.Lost = "turn-first", "recorded"
	third := ContinueCommand(following(id, "second", "third"))
	if out, err := e.call(handofffixture.Allowed).Continue(ctx, third); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e.Codex.Stale, e.Codex.Lost = "", ""
	pending := e.Bytes()
	e = e.restart()
	call := e.call(handofffixture.Allowed)
	if got, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "third"}); !errors.Is(err, task.ErrUnknown) || got != nil {
		t.Fatal("third inherited an answer", got, err)
	}
	if s := e.status(id); s.Row.Pending != task.Continue || s.Row.DispatchID != "second" || s.Row.Lifecycle != task.Completed || s.Reference != second.Reference {
		t.Fatal(s)
	}
	if got, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "second"}); err != nil || got.Text != "second answer" {
		t.Fatal(got, err)
	}
	if out, err := call.Continue(ctx, third); err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	if _, err := call.Create(ctx, creating("other")); !errors.Is(err, task.ErrBusy) || e.Codex.Sent() != 3 || !bytes.Equal(pending, e.Bytes()) {
		t.Fatal("folder released, launch repeated or journal changed", err, e.Codex.Sent())
	}
}

// Another task took the folder since the turn ended.
func TestContinueDoesNotShareTheFolder(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.End("op", task.Completed, "")
	e.created("second")
	if _, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); !errors.Is(err, task.ErrBusy) || e.Codex.Sent() != 2 {
		t.Fatal("two workers in one folder", err)
	}
	e.Codex.End("second", task.Completed, "")
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("the other one has ended", out, err)
	}
}

// The caller goes after the grant was read and before anything is stored. That
// costs the task nothing, also when it is the first change of an engine run.
func TestARefusedContinueCanBeAskedAgain(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		e.Codex.End("op", task.Completed, "")
		e.status(id)
		if restarted {
			e = e.restart()
		}
		stored := e.Bytes()
		for range 2 {
			command, asked := ContinueCommand(following(id, "op", "gone")), 0
			caller := func(context.Context) error {
				if asked++; asked > 2 {
					return task.ErrState
				}
				return nil
			}
			if out, err := e.call(caller).Continue(context.Background(), command); err == nil || errors.Is(err, task.ErrUnknown) || e.Codex.Sent() != 1 || !bytes.Equal(stored, e.Bytes()) {
				t.Fatal(restarted, out, err)
			}
		}
		if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
			t.Fatal(restarted, "refused for good", out, err)
		}
	}
}

func TestContinueCannotReuseThePreviousCommandGrant(t *testing.T) {
	e := start(t)
	id := e.created("first")
	e.Codex.End("first", task.Completed, "saved")
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		access := publication.AgentAccess{Allowed: true, Commands: "workspace", Read: true, Write: true}
		return access.Covers(q.Sandbox), nil
	}
	out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "first", "next")))
	if err != task.ErrUnsupported || out != nil || e.Codex.Sent() != 1 {
		t.Fatal(out, err, e.Codex.Sent())
	}
}
