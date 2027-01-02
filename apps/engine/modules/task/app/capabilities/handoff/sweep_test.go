package handoff

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// collecting is a run whose reader looks over the engine's journal and Codex. Its
// pause between observations is compressed.
func collecting(t *testing.T, e *handofffixture.Engine, grants capabilityport.HandoffGrants) *Capability {
	t.Helper()
	d := parts()
	d.Rights.Create = true
	d.Clock, d.Deadlines, d.Lifetime = e, sweepDeadline(e.Compressed(collectionPause)), e
	d.Open = sweepOpener(func(launched func()) (capabilityport.HandoffParts, error) { return e.Ports(grants, launched), nil })
	run := New(d)
	t.Cleanup(func() {
		if err := run.Retire(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return run
}

func saved(t *testing.T, e *handofffixture.Engine) capabilityport.HandoffGrants {
	t.Helper()
	grant, err := e.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return handofffixture.Fixed{Grant: *grant}
}

func opening(t *testing.T, run *Capability) {
	t.Helper()
	if _, err := run.Open(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectLeavesTheFirstLookToTheCaller(t *testing.T) {
	e := handofffixture.Start(t)
	e.Created("op")
	e.Codex.Hang = make(chan struct{}, 1)
	c := collecting(t, e, saved(t, e))
	paused, compressed := make(chan struct{}, 8), c.deadlines.WithDeadline
	c.deadlines = sweepDeadline(func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
		if end.Equal(e.Now().Add(collectionPause)) {
			paused <- struct{}{}
			return context.WithCancel(ctx)
		}
		return compressed(ctx, end)
	})
	opening(t, c)
	select {
	case <-paused:
	case <-e.Codex.Hang:
		t.Fatal("the reader looked before its pause")
	case <-time.After(5 * time.Second):
		t.Fatal("the reader never woke")
	}
}

func TestCollectionReachesAnotherTaskBesideAReleasedStart(t *testing.T) {
	e := handofffixture.Start(t)
	first, second := "first", "second"
	if e.TaskID(first) > e.TaskID(second) {
		first, second = second, first
	}
	e.Codex.Lost = "thread"
	if _, err := e.Effects.Create(t.Context(), capabilityport.CreateParams{
		Party:    e.Party(handofffixture.Allowed),
		Creation: handofffixture.Creating(first),
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := e.Records.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := e.Records.Release(t.Context(), repoport.ReleaseTaskParams{
		Owner:  e.Grant.Origin.OwnerID,
		Target: rows[0].Release,
		At:     1000,
	}); err != nil {
		t.Fatal(err)
	}
	e.Codex.Lost = ""
	e.Created(second)
	e.Codex.End(second, task.Completed, "answer")
	look, err := e.Observation.Sweep(t.Context(), capabilityport.SweepParams{
		After: "",
		Kept:  nil,
	})
	if err != nil || !look.Unfinished || look.Last != e.TaskID(first) {
		t.Fatal(look, err)
	}
	if next, err := e.Observation.Sweep(t.Context(), capabilityport.SweepParams{
		After: look.Last,
		Kept:  nil,
	}); err != nil || !next.Unfinished {
		t.Fatal(next, err)
	}
	op, err := e.Store.FindOperation(t.Context(), second)
	if err != nil || op.Receipt.Result != "answer" {
		t.Fatal(op, err)
	}
}

func TestTheCollectorDoesNotPollForAMissingCodex(t *testing.T) {
	e := handofffixture.Start(t)
	e.Created("op")
	w := e.Ways()
	w.Missing = func(task.Binding) error { return &domain.CodexFailure{Code: codex.DaemonUnavailable} }
	c := collecting(t, e, e)
	opening(t, c)
	for deadline := time.Now().Add(5 * time.Second); w.Looks() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the reader never looked")
		}
	}
	// The pause of these readers is a millisecond.
	time.Sleep(50 * time.Millisecond)
	if w.Looks() != 1 {
		t.Fatal("polled", w.Looks())
	}
}

type sweepDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)

func (f sweepDeadline) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return f(ctx, end)
}

func (sweepDeadline) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}

type sweepOpener func(func()) (capabilityport.HandoffParts, error)

func (f sweepOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}
