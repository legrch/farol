package handoff

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func unfinished(t *testing.T, e *engine) bool {
	t.Helper()
	out, err := e.Collect(context.Background(), CollectCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Unfinished
}

func TestCollectWaitsForHistoryAndKeepsTheAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	ctx := context.Background()
	if err := e.codex.report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
		t.Fatal(err)
	}
	if !unfinished(t, e) {
		t.Fatal("terminal event was treated as the answer")
	}
	e.codex.end("op", task.Completed, "answer")
	e.codex.down = true
	if !unfinished(t, e) {
		t.Fatal("lost the final read")
	}
	e.codex.down = false
	if unfinished(t, e) {
		t.Fatal("kept observing a finished run")
	}
	e = e.restart()
	e.codex.down = true
	out, err := For(e.Service, allowed).Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})
	if err != nil || !out.Retained || out.Text != "answer" || len(e.clients) != 0 || e.codex.sent() != 1 {
		t.Fatal(out, err, len(e.clients), e.codex.sent())
	}
}

// A fixed publication has no mutable read counter. The provider and the
// filesystem journal are the same ones the foreground calls see.
type fixedGrant struct{ grant capability.HandoffGrant }

func (g fixedGrant) Current(context.Context) (*capability.HandoffGrant, error) {
	return &g.grant, nil
}

func collecting(t *testing.T, e *engine, slot *slotted) *Connector {
	t.Helper()
	grant, err := e.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return collectingWith(t, e, slot, fixedGrant{*grant})
}

func collectingWith(t *testing.T, e *engine, slot *slotted, grants capability.HandoffGrants) *Connector {
	t.Helper()
	d := parts()
	d.Rights.Create = true
	d.Clock, d.Grants = e, grants
	d.Open = func() (Dependencies, error) {
		deps := e.d
		deps.Grants = d.Grants
		return deps, nil
	}
	d.WithDeadline = func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
		// Compress only the pause between observations.
		if end.Equal(e.Now().Add(collectionPause)) {
			return context.WithTimeout(ctx, time.Millisecond)
		}
		if end.Before(time.Now()) {
			return context.WithTimeout(ctx, end.Sub(e.Now()))
		}
		return context.WithDeadline(ctx, end)
	}
	d.Retire = func(ctx context.Context, join func(context.Context) bool) error {
		_, err := e.lifetime.Close(ctx, profile.CloseCommand{})
		if !join(ctx) {
			return task.ErrUnknown
		}
		return err
	}
	run := NewRun(d)
	t.Cleanup(func() {
		if err := run.Retire(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return run.Over(slot.slot())
}

// Read only the underlying journal. Status or Result would themselves collect.
func waitForAnswer(t *testing.T, e *engine, answer string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		op, err := e.store.Lookup(ctx, "op")
		if err != nil {
			t.Fatal(err)
		}
		if op != nil && op.Settled && op.Receipt.Lifecycle == task.Completed {
			if op.Receipt.Result != answer || e.codex.sent() != 1 {
				t.Fatal(op.Receipt, e.codex.sent())
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCollectAfterCallerLeaves(t *testing.T) {
	for _, when := range []string{"before acknowledgement", "after acknowledgement"} {
		t.Run(when, func(t *testing.T) {
			e, slot := start(t), &slotted{}
			c := collecting(t, e, slot)
			ctx := context.Background()
			if when == "before acknowledgement" {
				e.codex.lost = "turn"
				e.codex.began = func() { slot.withdrawn.Store(true) }
			} else {
				slot.asked = func() {
					if op, err := e.store.Lookup(ctx, "op"); err == nil && op != nil && op.Settled {
						slot.withdrawn.Store(true)
					}
				}
			}
			cmd := creating("op")
			cmd.DeadlineMillis = deadline()
			if out, err := c.Create(ctx, cmd); out != nil || !errors.Is(err, task.ErrUnknown) {
				t.Fatal(out, err)
			}
			e.codex.end("op", task.Completed, "saved")
			waitForAnswer(t, e, "saved")
			if out, err := c.Result(ctx, ResultQuery{TaskID: e.taskID("op"), DispatchID: "op"}); err == nil || out != nil {
				t.Fatal("withdrawn slot read a saved answer", out, err)
			}
		})
	}
}

func TestCollectLeavesTheFirstLookToTheCaller(t *testing.T) {
	e := start(t)
	e.created("op")
	e.codex.hang = make(chan struct{}, 1)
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
	case <-e.codex.hang:
		t.Fatal("the reader looked before its pause")
	case <-time.After(5 * time.Second):
		t.Fatal("the reader never woke")
	}
}

func TestCollectStopsWithTheProfileAndReopensWithoutSending(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.hang = make(chan struct{}, 1)
	c := collecting(t, e, &slotted{})
	ctx := context.Background()
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.codex.hang:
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
	e.codex.hang = nil
	e.codex.end("op", task.Completed, "while stopped")
	e = e.restart()
	c = collecting(t, e, &slotted{})
	if _, err := c.List(ctx, ListQuery{}); err != nil {
		t.Fatal(err)
	}
	waitForAnswer(t, e, "while stopped")
}

func TestCollectKeepsUnprovedLaunchPending(t *testing.T) {
	e := start(t)
	e.codex.lost = "thread"
	ctx := context.Background()
	out, err := For(e.Service, allowed).Create(ctx, creating("op"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e = e.restart()
	for range 2 {
		if !unfinished(t, e) {
			t.Fatal("gave up on an unproved launch")
		}
	}
	row, err := e.store.Read(ctx, out.TaskID)
	if err != nil || row.Pending != "op" || row.Task.Lifecycle != task.Unknown || e.codex.sent() != 1 {
		t.Fatal(row, err, e.codex.sent())
	}
}

func TestCollectDistinguishesNeverKnownFromAnUnreadableAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.lost = "start"
	ctx := context.Background()
	if _, err := For(e.Service, allowed).Message(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.codex.end("op", task.Completed, "")
	if unfinished(t, e) {
		t.Fatal("kept polling a completed turn")
	}
	e = e.restart()
	call := For(e.Service, allowed)
	op, err := call.Operation(ctx, OperationQuery{OperationID: "steer"})
	if err != nil || op.Receipt != neverKnown {
		t.Fatal(op, err)
	}
	out, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})
	if err != nil || out.Retained || !out.Observed || out.Lifecycle != task.Completed || e.codex.sent() != 2 || len(e.clients) != 0 {
		t.Fatal(out, err, e.codex.sent())
	}
}

func TestCollectRequiresTheCurrentProfileGrant(t *testing.T) {
	e := start(t)
	e.created("op")
	e.codex.end("op", task.Completed, "hidden")
	e = e.restart()
	ctx := context.Background()
	e.grant.Control = false
	if _, err := e.Collect(ctx, CollectCommand{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	e.grant.Control = true
	other := e.grant.Selection.(selection)
	other.binding.Model = "other"
	e.grant.Selection = other
	if unfinished(t, e) || len(e.clients) != 0 || e.codex.sent() != 1 {
		t.Fatal("observed under another selection")
	}
}

type stagedGrants chan capability.HandoffGrant

func (g stagedGrants) Current(ctx context.Context) (*capability.HandoffGrant, error) {
	select {
	case grant := <-g:
		return &grant, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestCollectionWakesWhenProofArrivesAndPublicationReturns(t *testing.T) {
	e := start(t)
	e.created("op")
	e.codex.end("op", task.Completed, "saved")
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
	selected := other.Selection.(selection)
	selected.binding.Model = "another"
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
	if e.codex.sent() != 1 || len(e.clients) != 1 {
		t.Fatal("unexpected dispatch or connection", e.codex.sent(), len(e.clients))
	}
}

func TestCollectionReachesAnotherTaskBesideAReleasedStart(t *testing.T) {
	e := start(t)
	first, second := "first", "second"
	if e.taskID(first) > e.taskID(second) {
		first, second = second, first
	}
	e.codex.lost = "thread"
	if _, err := For(e.Service, allowed).Create(t.Context(), creating(first)); err != nil {
		t.Fatal(err)
	}
	o := e.owner(&ownerWay{e: e})
	rows, err := o.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := o.Release(t.Context(), ReleaseCommand{Target: rows[0].Release}); err != nil {
		t.Fatal(err)
	}
	e.codex.lost = ""
	e.created(second)
	e.codex.end(second, task.Completed, "answer")
	look, err := e.Collect(t.Context(), CollectCommand{})
	if err != nil || !look.Unfinished || look.Last != e.taskID(first) {
		t.Fatal(look, err)
	}
	if next, err := e.Collect(t.Context(), CollectCommand{After: look.Last}); err != nil || !next.Unfinished {
		t.Fatal(next, err)
	}
	op, err := e.store.Lookup(t.Context(), second)
	if err != nil || op.Receipt.Result != "answer" {
		t.Fatal(op, err)
	}
}
