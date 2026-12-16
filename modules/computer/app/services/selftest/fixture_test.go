package selftest

import (
	"context"
	"testing"
)

func TestFixturesRoundTrip(t *testing.T) {
	a := AttemptFixture{Workspace: "work", Path: "p", Generation: 3, Created: true, Attempted: true}.Attempt()
	if got := AttemptFixtureOf(a); got.Workspace != "work" || got.Path != "p" || got.Generation != 3 || !got.Created || !got.Attempted {
		t.Fatal("attempt fixture", got)
	}
	h := newHarness(t, context.Background())
	cancelled := false
	run := RunFixtureFor(context.Background(), h.v, original, "work", func() { cancelled = true })
	f := FixtureOf(h.v)
	f.SetRun(run)
	f.SetStagePending(true)
	f.SetStageClosed(true)
	if f.Run() != run || !f.StagePending() || !f.StageClosed() || !f.Baseline() || f.Parent() != "settled" {
		t.Fatal("state fixture")
	}
	EditRun(run, func(r *RunFixture) { r.Active = true })
	if !RunFixtureOf(run).Active {
		t.Fatal("run fixture")
	}
	run.cancel()
	if !cancelled {
		t.Fatal("cancel hook")
	}
}
