package handoff

import (
	"context"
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
	out, err := forCaller(e.Service, allowed).Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})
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

func TestCollectKeepsUnprovedLaunchPending(t *testing.T) {
	e := start(t)
	e.codex.lost = "thread"
	ctx := context.Background()
	out, err := forCaller(e.Service, allowed).Create(ctx, creating("op"))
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
	if _, err := forCaller(e.Service, allowed).Message(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.codex.end("op", task.Completed, "")
	if unfinished(t, e) {
		t.Fatal("kept polling a completed turn")
	}
	e = e.restart()
	call := forCaller(e.Service, allowed)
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

func TestCollectionReachesAnotherTaskBesideAReleasedStart(t *testing.T) {
	e := start(t)
	first, second := "first", "second"
	if e.taskID(first) > e.taskID(second) {
		first, second = second, first
	}
	e.codex.lost = "thread"
	if _, err := forCaller(e.Service, allowed).Create(t.Context(), creating(first)); err != nil {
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
