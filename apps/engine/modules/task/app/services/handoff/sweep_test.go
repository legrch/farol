package handoff

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func unfinished(t *testing.T, e *engine) bool {
	t.Helper()
	out, err := e.sweep(context.Background(), sweepCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Unfinished
}

func TestCollectWaitsForHistoryAndKeepsTheAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	ctx := context.Background()
	if err := e.Codex.Report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
		t.Fatal(err)
	}
	if !unfinished(t, e) {
		t.Fatal("terminal event was treated as the answer")
	}
	e.Codex.End("op", task.Completed, "answer")
	e.Codex.Down = true
	if !unfinished(t, e) {
		t.Fatal("lost the final read")
	}
	e.Codex.Down = false
	if unfinished(t, e) {
		t.Fatal("kept observing a finished run")
	}
	e = e.restart()
	e.Codex.Down = true
	out, err := e.call(handofffixture.Allowed).Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})
	if err != nil || !out.Retained || out.Text != "answer" || len(e.Clients) != 0 || e.Codex.Sent() != 1 {
		t.Fatal(out, err, len(e.Clients), e.Codex.Sent())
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
		_, err := e.Lifetime.Close(ctx, profile.CloseCommand{})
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
		op, err := e.Store.Lookup(ctx, "op")
		if err != nil {
			t.Fatal(err)
		}
		if op != nil && op.Settled && op.Receipt.Lifecycle == task.Completed {
			if op.Receipt.Result != answer || e.Codex.Sent() != 1 {
				t.Fatal(op.Receipt, e.Codex.Sent())
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCollectKeepsUnprovedLaunchPending(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "thread"
	ctx := context.Background()
	out, err := e.call(handofffixture.Allowed).Create(ctx, creating("op"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	e = e.restart()
	for range 2 {
		if !unfinished(t, e) {
			t.Fatal("gave up on an unproved launch")
		}
	}
	row, err := e.Store.Read(ctx, out.TaskID)
	if err != nil || row.Pending != "op" || row.Task.Lifecycle != task.Unknown || e.Codex.Sent() != 1 {
		t.Fatal(row, err, e.Codex.Sent())
	}
}

func TestCollectDistinguishesNeverKnownFromAnUnreadableAnswer(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Lost = "start"
	ctx := context.Background()
	if _, err := e.call(handofffixture.Allowed).Message(ctx, following(id, "op", "steer")); err != nil {
		t.Fatal(err)
	}
	e.Codex.End("op", task.Completed, "")
	if unfinished(t, e) {
		t.Fatal("kept polling a completed turn")
	}
	e = e.restart()
	call := e.call(handofffixture.Allowed)
	op, err := call.Operation(ctx, OperationQuery{OperationID: "steer"})
	if err != nil || op.Receipt != neverKnown {
		t.Fatal(op, err)
	}
	out, err := call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})
	if err != nil || out.Retained || !out.Observed || out.Lifecycle != task.Completed || e.Codex.Sent() != 2 || len(e.Clients) != 0 {
		t.Fatal(out, err, e.Codex.Sent())
	}
}

func TestCollectRequiresTheCurrentProfileGrant(t *testing.T) {
	e := start(t)
	e.created("op")
	e.Codex.End("op", task.Completed, "hidden")
	e = e.restart()
	ctx := context.Background()
	e.Grant.Control = false
	if _, err := e.sweep(ctx, sweepCommand{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	e.Grant.Control = true
	other := e.Grant.Selection.(handofffixture.Selection)
	other.Bound.Model = "other"
	e.Grant.Selection = other
	if unfinished(t, e) || len(e.Clients) != 0 || e.Codex.Sent() != 1 {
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
	if e.TaskID(first) > e.TaskID(second) {
		first, second = second, first
	}
	e.Codex.Lost = "thread"
	if _, err := e.call(handofffixture.Allowed).Create(t.Context(), creating(first)); err != nil {
		t.Fatal(err)
	}
	o := e.owner(&handofffixture.OwnerWay{E: e.Engine})
	rows, err := o.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := o.Release(t.Context(), ReleaseCommand{Target: rows[0].Release}); err != nil {
		t.Fatal(err)
	}
	e.Codex.Lost = ""
	e.created(second)
	e.Codex.End(second, task.Completed, "answer")
	look, err := e.sweep(t.Context(), sweepCommand{})
	if err != nil || !look.Unfinished || look.Last != e.TaskID(first) {
		t.Fatal(look, err)
	}
	if next, err := e.sweep(t.Context(), sweepCommand{After: look.Last}); err != nil || !next.Unfinished {
		t.Fatal(next, err)
	}
	op, err := e.Store.Lookup(t.Context(), second)
	if err != nil || op.Receipt.Result != "answer" {
		t.Fatal(op, err)
	}
}

func looked(t *testing.T, e *engine, c sweepCommand) *sweepResult {
	t.Helper()
	out, err := e.sweep(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheCollectorStartsNoCodexAndKeepsItsGrantWhileItHolds(t *testing.T) {
	e := start(t)
	e.created("op")
	w := e.Ways()
	first := looked(t, e, sweepCommand{})
	if !first.Unfinished || first.Grant == nil || !slices.Equal(w.Begins, []bool{false}) || !slices.Equal(w.Free, []bool{true}) {
		t.Fatal(first, w.Begins, w.Free)
	}
	if next := looked(t, e, sweepCommand{Grant: first.Grant}); next.Grant != first.Grant || w.Looks() != 1 {
		t.Fatal(next, w.Looks())
	}
	w.Stale = task.ErrIdentity
	if next := looked(t, e, sweepCommand{Grant: first.Grant}); next.Grant == first.Grant || w.Looks() != 2 {
		t.Fatal(next, w.Looks())
	}
	w.Stale = nil
	expired := *first.Grant
	expired.ExpiresAt = e.Now()
	if next := looked(t, e, sweepCommand{Grant: &expired}); next.Grant == &expired || w.Looks() != 3 {
		t.Fatal(next, w.Looks())
	}
	another := *first.Grant
	chosen := another.Selection.(handofffixture.Selection)
	chosen.Bound.Model = "another"
	another.Selection = chosen
	if next := looked(t, e, sweepCommand{Grant: &another}); next.Grant == &another || w.Looks() != 4 {
		t.Fatal(next, w.Looks())
	}
}

func TestARefusedRowDoesNotStarveTheNext(t *testing.T) {
	for _, refusal := range []error{task.ErrAgentWorkspace, task.ErrIdentity, task.ErrAgentProject} {
		e, one, two := elsewhere(t, false)
		w := e.Ways()
		folder := map[string]string{one: "/fixture/project", two: "/fixture/other"}
		ids := []string{min(one, two), max(one, two)}
		refused := folder[ids[0]]
		w.Missing = func(b task.Binding) error {
			if b.Writer.Path == refused {
				return refusal
			}
			return nil
		}
		if out := looked(t, e, sweepCommand{}); out.Last != ids[1] || w.Looks() != 2 {
			t.Fatal(out, w.Looks())
		}
		// Once round at most, and then the look sleeps.
		w.Missing = func(task.Binding) error { return refusal }
		if out := looked(t, e, sweepCommand{}); out.Unfinished || w.Looks() != 4 {
			t.Fatal(out, w.Looks())
		}
		// The next task settles beside the one that is refused.
		w.Missing = func(b task.Binding) error {
			if b.Writer.Path == refused {
				return refusal
			}
			return nil
		}
		e.Codex.End(map[string]string{one: "op", two: "second"}[ids[1]], task.Completed, "done")
		if out := looked(t, e, sweepCommand{}); out.Last != ids[1] {
			t.Fatal(out)
		}
		if found, err := e.Store.Read(t.Context(), ids[1]); err != nil || found.Task.Lifecycle != task.Completed {
			t.Fatal("the next task did not settle", found, err)
		}
	}
}

func TestAMissingCodexEndsTheLook(t *testing.T) {
	e, _, _ := elsewhere(t, false)
	w := e.Ways()
	missing := &codexdomain.Failure{Code: codexdomain.DaemonUnavailable}
	w.Missing = func(task.Binding) error { return missing }
	if _, err := e.sweep(context.Background(), sweepCommand{}); !errors.Is(err, missing) || w.Looks() != 1 {
		t.Fatal(err, w.Looks())
	}
}

func TestTheCollectorDoesNotPollForAMissingCodex(t *testing.T) {
	e := start(t)
	e.created("op")
	w := e.Ways()
	w.Missing = func(task.Binding) error { return &codexdomain.Failure{Code: codexdomain.DaemonUnavailable} }
	c := collectingWith(t, e, &slotted{}, e)
	if _, err := c.List(context.Background(), ListQuery{}); err != nil {
		t.Fatal(err)
	}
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

// An approval that ran out refuses the kept grant and the making of a new one: the
// look reads no Codex and writes nothing.
func TestALookWithoutAGrantReadsNoCodexAndWritesNothing(t *testing.T) {
	e := start(t)
	e.created("op")
	w := e.Ways()
	first := looked(t, e, sweepCommand{})
	e.Codex.End("op", task.Completed, "answer")
	before, clients := e.Bytes(), len(e.Clients)
	w.Stale, w.Missing = task.ErrUnavailable, func(task.Binding) error { return task.ErrUnavailable }
	if out, err := e.sweep(context.Background(), sweepCommand{Grant: first.Grant}); err != task.ErrUnavailable || out != nil {
		t.Fatal(out, err)
	}
	if !bytes.Equal(before, e.Bytes()) || len(e.Clients) != clients || w.Looks() != 2 {
		t.Fatal("read or wrote", len(e.Clients), clients, w.Looks())
	}
}
