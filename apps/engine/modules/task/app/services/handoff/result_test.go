package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// A completed turn that left no text ended, and its result is not held as the one
// it gave. A turn that ended otherwise gave none.
func TestACompletedResultWithoutATextIsNotRetained(t *testing.T) {
	for end, retained := range map[task.Lifecycle]bool{task.Completed: false, task.Failed: true, task.Interrupted: true} {
		e := start(t)
		id := e.created("op")
		e.Codex.End("op", end, "")
		e.status(id)
		out, err := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
		if err != nil || out.Lifecycle != end || out.Retained != retained || !out.Observed || out.Text != "" {
			t.Fatal(end, out, err)
		}
	}
}

func TestThreeRunsKeepTheirOwnAnswersAcrossRestart(t *testing.T) {
	ctx := context.Background()
	e := start(t)
	id := e.created("first")
	runs := []struct {
		id     string
		state  task.Lifecycle
		answer string
	}{
		{"first", task.Completed, "original answer"},
		{"second", task.Failed, "failure details"},
		{"third", task.Interrupted, "partial answer"},
	}
	for i, run := range runs {
		if i > 0 {
			cmd := ContinueCommand(following(id, runs[i-1].id, run.id))
			out, err := e.call(handofffixture.Allowed).Continue(ctx, cmd)
			if err != nil || out.DispatchID != run.id {
				t.Fatal(out, err)
			}
			current, err := e.call(handofffixture.Allowed).Result(ctx, ResultQuery{TaskID: id, DispatchID: run.id})
			if err != nil || current.Lifecycle != task.Running || current.Text != "" || current.Retained {
				t.Fatal("inherited an answer", current, err)
			}
		}
		e.Codex.End(run.id, run.state, run.answer)
		if row := e.status(id).Row; row.DispatchID != run.id || row.Lifecycle != run.state {
			t.Fatal(row)
		}
	}
	e = e.restart()
	call := e.call(handofffixture.Allowed)
	if _, err := call.Continue(ctx, ContinueCommand(following(id, "first", "stale"))); !errors.Is(err, task.ErrDispatch) {
		t.Fatal("accepted a stale run", err)
	}
	e.Codex.Down = true
	for _, run := range runs {
		got, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: run.id})
		if err != nil || got.TaskID != id || got.DispatchID != run.id || got.Lifecycle != run.state || !got.Retained || got.Text != run.answer {
			t.Fatal(run, got, err)
		}
	}
	if e.Codex.Sent() != len(runs) {
		t.Fatal("unexpected launch count", e.Codex.Sent())
	}
}
