package selftest

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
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

func TestSetPlanAndRegisteredFixtures(t *testing.T) {
	h := newHarness(t, context.Background())
	x := h.execution(t, &durableStore{}, passing, nil, 0)
	owner := &plannedOwner{ids: v1IDs}
	SetPlan(x, owner, 1)
	if out := x.Execute(context.Background()); out.Status != "partial" || len(owner.calls) != 7 {
		t.Fatal("plan fixture not executed", out)
	}
	if PreflightOf(x)(context.Background()) != nil {
		t.Fatal("preflight fixture")
	}
	if Registered(h.v) != 0 {
		t.Fatal("empty registry")
	}
	if _, err := Select(h.v, x); err != nil || Registered(h.v) != 1 {
		t.Fatal("registry fixture", err)
	}
}

// StageOwnerFunc is a stage owner over one func.
type StageOwnerFunc func(context.Context, func(context.Context, int, port.Root) error) error

// Run calls f.
func (f StageOwnerFunc) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	return f(ctx, use)
}
