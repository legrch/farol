package handoff

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReleaseUsesNoGrantAndCannotOvertakeDispatch(t *testing.T) {
	e := start(t)
	e.codex.lost = "thread"
	out, err := forCaller(e.Service, allowed).Create(t.Context(), creating("op"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	o := e.switchedOff().owner(&ownerWay{e: e})
	rows, err := o.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Release.OperationID != "op" {
		t.Fatal(rows, err)
	}
	c := ReleaseCommand{Target: rows[0].Release}
	held, err := e.d.Lifetime.Claim("op", owner)
	if err != nil {
		t.Fatal(err)
	}
	if busy, err := o.List(t.Context()); err != nil || len(busy) != 1 || busy[0].Release != (task.Release{}) {
		t.Fatal("offered a release during dispatch", busy, err)
	}
	before := e.bytes()
	if _, err := o.Release(t.Context(), c); err != capability.ErrHandoffHeld || !bytes.Equal(before, e.bytes()) {
		t.Fatal(err)
	}
	held()
	got, err := o.Release(t.Context(), c)
	if err != nil || got.ReleasedAt == 0 {
		t.Fatal(got, err)
	}
	before = e.bytes()
	if again, err := o.Release(t.Context(), c); err != nil || *again != *got || !bytes.Equal(before, e.bytes()) || e.codex.sent() != 1 {
		t.Fatal(again, err)
	}
}

func (o *ownerScript) Release(context.Context, ReleaseCommand) (*ReleaseResult, error) {
	return nil, task.ErrUnavailable
}

func TestLateProofEndsReleaseBeforeObservation(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		for _, release := range []bool{false, true} {
			t.Run(string(action)+map[bool]string{true: "/released", false: "/offered"}[release], func(t *testing.T) {
				ctx := t.Context()
				e := start(t)
				id := e.taskID("late")
				call := forCaller(e.Service, allowed)
				if action == task.Continue {
					id = e.created("first")
					e.codex.end("first", task.Completed, "")
					e.codex.lost = "turn"
					if out, err := call.Continue(ctx, ContinueCommand(following(id, "first", "late"))); err != nil || out.Receipt.State != task.Uncertain {
						t.Fatal(out, err)
					}
				} else {
					e.codex.lost = "turn"
					if out, err := call.Create(ctx, creating("late")); err != nil || out.Receipt.State != task.Uncertain {
						t.Fatal(out, err)
					}
				}
				o := e.owner(&ownerWay{e: e})
				rows, err := o.List(ctx)
				if err != nil || len(rows) != 1 || rows[0].Release.OperationID != "late" {
					t.Fatal(rows, err)
				}
				command := ReleaseCommand{Target: rows[0].Release}
				var recorded *ReleaseResult
				if release {
					if recorded, err = o.Release(ctx, command); err != nil {
						t.Fatal(err)
					}
				}
				e.codex.lost, e.codex.observeFails = "", true
				if s := e.status(id); s.Observed || s.Row.Pending != action {
					t.Fatal(s)
				}
				e = e.restart()
				op, err := e.store.Lookup(ctx, "late")
				if err != nil || op.Settled || op.Receipt.State != task.Uncertain || op.Lineage != (task.Reference{ThreadID: "thread-" + id, TurnID: "turn-late"}) {
					t.Fatal(op, err)
				}
				o = e.owner(&ownerWay{e: e})
				if rows, err := o.List(ctx); err != nil || len(rows) != 1 || rows[0].Release != (task.Release{}) || rows[0].ReleasedAt != 0 {
					t.Fatal(rows, err)
				}
				again, err := o.Release(ctx, command)
				if release && (err != nil || *again != *recorded) || !release && err != task.ErrConflict {
					t.Fatal(again, err)
				}
				sent := e.codex.sent()
				if _, err := forCaller(e.Service, allowed).Create(ctx, creating("other")); err != task.ErrBusy || e.codex.sent() != sent {
					t.Fatal(err, e.codex.sent())
				}
				e.codex.observeFails = false
				e.codex.end("late", task.Completed, "done")
				e.created("other")
			})
		}
	}
}
