package handoff

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestCollectAfterCallerLeaves(t *testing.T) {
	for _, when := range []string{"before acknowledgement", "after acknowledgement"} {
		t.Run(when, func(t *testing.T) {
			e, slot := start(t), &slotted{}
			c := collecting(t, e, slot)
			ctx := context.Background()
			if when == "before acknowledgement" {
				e.Codex.Lost = "turn"
				e.Codex.Began = func() { slot.withdrawn.Store(true) }
			} else {
				slot.asked = func() {
					if op, err := e.Store.Lookup(ctx, "op"); err == nil && op != nil && op.Settled {
						slot.withdrawn.Store(true)
					}
				}
			}
			cmd := creating("op")
			cmd.DeadlineMillis = deadline()
			if out, err := c.Create(ctx, cmd); out != nil || !errors.Is(err, task.ErrUnknown) {
				t.Fatal(out, err)
			}
			e.Codex.End("op", task.Completed, "saved")
			waitForAnswer(t, e, "saved")
			if out, err := c.Result(ctx, ResultQuery{TaskID: e.TaskID("op"), DispatchID: "op"}); err == nil || out != nil {
				t.Fatal("withdrawn slot read a saved answer", out, err)
			}
		})
	}
}

func TestCollectLeavesTheFirstLookToTheCaller(t *testing.T) {
	e := start(t)
	e.created("op")
	e.Codex.Hang = make(chan struct{}, 1)
	c := collecting(t, e, &slotted{})
	paused, compressed := make(chan struct{}, 8), c.run.within
	c.run.within = func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
		if end.Equal(e.Now().Add(collectionPause)) {
			paused <- struct{}{}
			return context.WithCancel(ctx)
		}
		return compressed(ctx, end)
	}
	if _, err := c.List(context.Background(), ListQuery{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-paused:
	case <-e.Codex.Hang:
		t.Fatal("the reader looked before its pause")
	case <-time.After(5 * time.Second):
		t.Fatal("the reader never woke")
	}
}

func TestCollectStopsWithTheProfileAndReopensWithoutSending(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Hang = make(chan struct{}, 1)
	c := collecting(t, e, &slotted{})
	ctx := context.Background()
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.Codex.Hang:
	case <-time.After(5 * time.Second):
		t.Fatal("no observation on opening")
	}
	answers := make(chan *StatusResult, 2)
	for range cap(answers) {
		go func() {
			reader := c.run.Over((&slotted{}).slot())
			s, err := reader.Status(ctx, StatusQuery{TaskID: id})
			if err != nil {
				t.Error(err)
			}
			answers <- s
		}()
	}
	for range cap(answers) {
		if s := <-answers; s == nil || s.Observed || s.Row.Lifecycle != task.Running {
			t.Error("status competed with the collector", s)
		}
	}
	if err := c.run.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	e.Codex.Hang = nil
	e.Codex.End("op", task.Completed, "while stopped")
	e = e.restart()
	c = collecting(t, e, &slotted{})
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	waitForAnswer(t, e, "while stopped")
}

func TestCollectionWakesWhenProofArrivesAndPublicationReturns(t *testing.T) {
	e := start(t)
	e.created("op")
	e.Codex.End("op", task.Completed, "saved")
	e = e.restart()
	grant, err := e.Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stages := make(stagedGrants)
	c := collectingWith(t, e, &slotted{}, stages)
	if _, err := c.run.tasks(); err != nil {
		t.Fatal(err)
	}
	offer := func(g capability.HandoffGrant) {
		t.Helper()
		select {
		case stages <- g:
		case <-time.After(2 * time.Second):
			t.Fatal("collector did not ask for a fresh grant")
		}
	}
	// The first pause has elapsed when the reader takes this unproved grant.
	unproved := *grant
	unproved.Control, unproved.Capabilities = false, task.Capabilities{}
	offer(unproved)
	other := *grant
	selected := other.Selection.(handofffixture.Selection)
	selected.Bound.Model = "another"
	other.Selection = selected
	c.run.Wake()
	offer(other)
	c.run.Wake()
	offer(*grant)
	waitForAnswer(t, e, "saved")
	if err := c.run.Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.run.Wake()
	if e.Codex.Sent() != 1 || len(e.Clients) != 1 {
		t.Fatal("unexpected dispatch or connection", e.Codex.Sent(), len(e.Clients))
	}
}
