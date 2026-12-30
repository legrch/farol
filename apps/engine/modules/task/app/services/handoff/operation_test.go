package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResultAndOperationComeFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	result := func() (*ResultResult, error) {
		return For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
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
	if out, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: "op"}); err != nil || !out.Accepted || out.TaskID != id || out.Action != task.Create || out.Receipt.State != task.Known {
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
	if out, err := For(e.Service, caller).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err == nil {
		t.Fatal("disclosed after the caller went", out)
	}
}
