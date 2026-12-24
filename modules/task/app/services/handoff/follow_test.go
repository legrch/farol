package handoff

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/domain/task"
)

func following(taskID, dispatchID, operation string) MessageCommand {
	return MessageCommand{Caller: allowed, OperationID: operation, TaskID: taskID, DispatchID: dispatchID, Message: "and this"}
}

func TestMessageSteersTheNamedTurnOnce(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.status(id) // An observation in between must not cost the steering.
	for range 2 {
		out, err := e.Message(context.Background(), following(id, "op", "steer"))
		if err != nil || out.Receipt.State != task.Known || out.DispatchID != "op" || e.codex.sent() != 2 {
			t.Fatal(out, err)
		}
	}
	for _, wrong := range []MessageCommand{following(id, "", "other"), following(id, "op", ""), following("", "op", "other"), {Caller: allowed, OperationID: "other", TaskID: id, DispatchID: "op", Message: " "}} {
		if _, err := e.Message(context.Background(), wrong); !errors.Is(err, task.ErrInvalid) || e.codex.sent() != 2 {
			t.Fatal(wrong, err)
		}
	}
	if _, err := e.Message(context.Background(), following(id, "stale", "other")); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
		t.Fatal("stale dispatch", err)
	}
	if _, err := e.Message(context.Background(), following(id, "op", "op")); !errors.Is(err, task.ErrConflict) {
		t.Fatal("the create's operation taken for a message", err)
	}
	for operation, want := range map[string]error{"other": task.ErrNotFound, "steer": task.ErrConflict} {
		if _, err := e.Message(context.Background(), following("t-000000000000000000000000", "op", operation)); !errors.Is(err, want) {
			t.Fatal(operation, err)
		}
	}
	e = e.restart()
	if _, err := e.Message(context.Background(), following(id, "op", "later")); !errors.Is(err, task.ErrState) || e.codex.sent() != 2 || e.status(id).Capabilities.Message {
		t.Fatal("steered after a restart", err)
	}
}

func TestContinueStartsTheNextTurnAfterEveryEnd(t *testing.T) {
	for _, end := range []task.Lifecycle{task.Completed, task.Failed, task.Interrupted} {
		for _, restarted := range []bool{false, true} {
			e := start(t)
			id := e.created("op")
			if _, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "early"))); !errors.Is(err, task.ErrState) {
				t.Fatal("continued a running turn", err)
			}
			e.codex.end("op", end, "first result")
			if restarted {
				e = e.restart()
			}
			for range 2 {
				out, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "next")))
				if err != nil || out.Receipt.State != task.Known || out.DispatchID != "next" || e.codex.sent() != 2 {
					t.Fatal(end, restarted, out, err)
				}
			}
			if _, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "again"))); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
				t.Fatal("continued an old turn", err)
			}
			if out, err := e.Message(context.Background(), following(id, "next", "steer")); err != nil || out.Receipt.State != task.Known {
				t.Fatal("the new turn takes no message", out, err)
			}
			first, err := e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: id, DispatchID: "op"})
			if err != nil || !first.Retained || first.Lifecycle != end || first.Text != "first result" {
				t.Fatal("the first result was lost", first, err)
			}
		}
	}
}

// The approval changed and nothing else: the task stays the caller's.
func TestAFollowUpUnderARenewedGrantUsesANewClient(t *testing.T) {
	e := start(t)
	id := e.created("op")
	renewed := e.grant.Selection.(selection)
	renewed.approval = "renewed"
	e.grant.Selection = renewed
	before := len(e.clients)
	if out, err := e.Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	if !e.clients[0].closed.Load() || len(e.clients) == before {
		t.Fatal("the client of the old grant is still used")
	}
}

// Another task took the folder since the turn ended.
func TestContinueDoesNotShareTheFolder(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.end("op", task.Completed, "")
	e.created("second")
	if _, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 2 {
		t.Fatal("two workers in one folder", err)
	}
	e.codex.end("second", task.Completed, "")
	if out, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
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
			command.Caller = func(context.Context) error {
				if asked++; asked > 2 {
					return task.ErrState
				}
				return nil
			}
			if out, err := e.Continue(context.Background(), command); err == nil || errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
				t.Fatal(restarted, out, err)
			}
		}
		if out, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
			t.Fatal(restarted, "refused for good", out, err)
		}
	}
}
