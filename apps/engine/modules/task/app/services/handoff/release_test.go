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
	out, err := For(e.Service, allowed).Create(t.Context(), creating("op"))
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
