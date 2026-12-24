package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/domain/task"
)

func TestStatusTellsWhatTheTaskCanDoNow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{Message: true, Cancel: true}) || !s.MayNeedApproval || !s.Reference.Complete(task.Codex) {
		t.Fatal(s)
	}
	e.grant.Control = false
	e.grant.ApprovalPolicy = "never"
	if s := e.status(id); s.Capabilities != (task.Capabilities{}) || s.MayNeedApproval {
		t.Fatal("control without the right to it", s)
	}
	e.grant.Control = true
	e.codex.end("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Capabilities != (task.Capabilities{Continue: true}) {
		t.Fatal(s)
	}
}

func TestARunningTurnThatCannotBeObservedIsUnknown(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.down = true
	if out, err := e.Status(context.Background(), StatusQuery{Caller: allowed, TaskID: id}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal(out, err)
	}
	e.codex.down = false
	if s := e.status(id); !s.Capabilities.Message {
		t.Fatal("a failed observation cost the steering", s)
	}
}

func TestResultAndOperationComeFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	result := func() (*ResultResult, error) {
		return e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: id, DispatchID: "op"})
	}
	if out, err := result(); err != nil || out.Retained || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
	e.codex.end("op", task.Completed, "done")
	e.status(id)
	e.codex.down = true // An ended turn needs no provider.
	if out, err := result(); err != nil || !out.Retained || out.Text != "done" {
		t.Fatal(out, err)
	}
	if out, err := e.Operation(context.Background(), OperationQuery{Caller: allowed, OperationID: "op"}); err != nil || !out.Accepted || out.TaskID != id || out.Action != task.Create || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	// The grant or the caller went while the answer was read.
	e.recheck = task.ErrState
	if out, err := result(); err == nil {
		t.Fatal("disclosed after the grant went", out)
	}
	e.recheck = nil
	asked := 0
	caller := func(context.Context) error {
		if asked++; asked > 1 {
			return task.ErrState
		}
		return nil
	}
	if out, err := e.Result(context.Background(), ResultQuery{Caller: caller, TaskID: id, DispatchID: "op"}); err == nil {
		t.Fatal("disclosed after the caller went", out)
	}
}
