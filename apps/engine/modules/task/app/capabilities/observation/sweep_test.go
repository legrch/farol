package observation_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestASweepFindsNothingInAnEmptyJournalAndWaitsForTheTurnstile(t *testing.T) {
	e := handofffixture.Start(t)
	if out, err := e.Observation.Sweep(context.Background(), capabilityport.SweepParams{
		After: "",
		Kept:  nil,
	}); err != nil || out != (capabilityport.HandoffSwept{}) {
		t.Fatal(out, err)
	}
	release, err := e.Served.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	kept := e.Grant
	if out, err := e.Observation.Sweep(context.Background(), capabilityport.SweepParams{
		After: "after",
		Kept:  &kept,
	}); err != nil || out != (capabilityport.HandoffSwept{
		Unfinished: true,
		Last:       "after",
		Grant:      &kept,
	}) {
		t.Fatal(out, err)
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
	row, err := e.Store.FindTask(ctx, out.TaskID)
	if err != nil || row.Pending != "op" || row.Task.Lifecycle() != task.Unknown || e.Codex.Sent() != 1 {
		t.Fatal(row, err, e.Codex.Sent())
	}
}

func TestCollectRequiresTheCurrentProfileGrant(t *testing.T) {
	e := start(t)
	e.Created("op")
	e.Codex.End("op", task.Completed, "hidden")
	e = e.restart()
	ctx := context.Background()
	e.Grant.Control = false
	if _, err := e.Observation.Sweep(ctx, capabilityport.SweepParams{
		After: "",
		Kept:  nil,
	}); err != domain.ErrUnavailable {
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

func TestTheCollectorStartsNoCodexAndKeepsItsGrantWhileItHolds(t *testing.T) {
	e := start(t)
	e.Created("op")
	w := e.Ways()
	first := looked(t, e, "", nil)
	if !first.Unfinished || first.Grant == nil || !slices.Equal(w.Begins, []bool{false}) || !slices.Equal(w.Free, []bool{true}) {
		t.Fatal(first, w.Begins, w.Free)
	}
	if next := looked(t, e, "", first.Grant); next.Grant != first.Grant || w.Looks() != 1 {
		t.Fatal(next, w.Looks())
	}
	w.Stale = domain.ErrIdentity
	if next := looked(t, e, "", first.Grant); next.Grant == first.Grant || w.Looks() != 2 {
		t.Fatal(next, w.Looks())
	}
	w.Stale = nil
	expired := *first.Grant
	expired.ExpiresAt = e.Now()
	if next := looked(t, e, "", &expired); next.Grant == &expired || w.Looks() != 3 {
		t.Fatal(next, w.Looks())
	}
	another := *first.Grant
	chosen := another.Selection.(handofffixture.Selection)
	chosen.Bound.Model = "another"
	another.Selection = chosen
	if next := looked(t, e, "", &another); next.Grant == &another || w.Looks() != 4 {
		t.Fatal(next, w.Looks())
	}
}

func TestARefusedRowDoesNotStarveTheNext(t *testing.T) {
	for _, refusal := range []error{domain.ErrAgentWorkspace, domain.ErrIdentity, domain.ErrAgentProject} {
		run, one, two := handofffixture.Elsewhere(t)
		e := &engine{run}
		w := e.Ways()
		folder := map[string]string{
			one: "/fixture/project",
			two: "/fixture/other",
		}
		ids := []string{min(one, two), max(one, two)}
		refused := folder[ids[0]]
		w.Missing = func(b task.Binding) error {
			if b.Writer.Path == refused {
				return refusal
			}
			return nil
		}
		if out := looked(t, e, "", nil); out.Last != ids[1] || w.Looks() != 2 {
			t.Fatal(out, w.Looks())
		}
		// Once round at most, and then the look sleeps.
		w.Missing = func(task.Binding) error { return refusal }
		if out := looked(t, e, "", nil); out.Unfinished || w.Looks() != 4 {
			t.Fatal(out, w.Looks())
		}
		// The next task settles beside the one that is refused.
		w.Missing = func(b task.Binding) error {
			if b.Writer.Path == refused {
				return refusal
			}
			return nil
		}
		e.Codex.End(map[string]string{
			one: "op",
			two: "second",
		}[ids[1]], task.Completed, "done")
		if out := looked(t, e, "", nil); out.Last != ids[1] {
			t.Fatal(out)
		}
		if found, err := e.Store.FindTask(t.Context(), ids[1]); err != nil || found.Task.Lifecycle() != task.Completed {
			t.Fatal("the next task did not settle", found, err)
		}
	}
}

func TestAMissingCodexEndsTheLook(t *testing.T) {
	run, _, _ := handofffixture.Elsewhere(t)
	e := &engine{run}
	w := e.Ways()
	missing := &domain.CodexFailure{Code: codex.DaemonUnavailable}
	w.Missing = func(task.Binding) error { return missing }
	if _, err := e.Observation.Sweep(context.Background(), capabilityport.SweepParams{
		After: "",
		Kept:  nil,
	}); !errors.Is(err, missing) || w.Looks() != 1 {
		t.Fatal(err, w.Looks())
	}
}

// An approval that ran out refuses the kept grant and the making of a new one: the
// look reads no Codex and writes nothing.
func TestALookWithoutAGrantReadsNoCodexAndWritesNothing(t *testing.T) {
	e := start(t)
	e.Created("op")
	w := e.Ways()
	first := looked(t, e, "", nil)
	e.Codex.End("op", task.Completed, "answer")
	before, clients := e.Bytes(), len(e.Clients)
	w.Stale, w.Missing = domain.ErrUnavailable, func(task.Binding) error { return domain.ErrUnavailable }
	if out, err := e.Observation.Sweep(context.Background(), capabilityport.SweepParams{
		After: "",
		Kept:  first.Grant,
	}); err != domain.ErrUnavailable || out != (capabilityport.HandoffSwept{}) {
		t.Fatal(out, err)
	}
	if !bytes.Equal(before, e.Bytes()) || len(e.Clients) != clients || w.Looks() != 2 {
		t.Fatal("read or wrote", len(e.Clients), clients, w.Looks())
	}
}
