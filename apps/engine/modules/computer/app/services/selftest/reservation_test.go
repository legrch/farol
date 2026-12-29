package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

func TestReservationPostWriteRefusalDoesNotPublishPermit(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	calls := 0
	x := h.execution(t, store, func(context.Context) error {
		calls++
		if calls > 1 {
			return errors.New("slot changed")
		}
		return nil
	}, owner, 0)
	if x.ReserveForStart(context.Background()) || store.admits != 1 {
		t.Fatal("unconfirmed reservation granted")
	}
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
		t.Fatal("unconfirmed reservation executed", out)
	}
}

func TestReservationIsDurableOneShotAndNeverRecoveredAsPermit(t *testing.T) {
	for _, mode := range []string{"new", "existing", "lost"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, context.Background())
			store := &durableStore{}
			if mode == "existing" {
				var err error
				store.record, err = mutation.RestoreSelfTest(testBinding(1), mutation.Prepared, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "lost" {
				store.admitErr = errors.New("lost acknowledgement")
			}
			owner := &plannedOwner{ids: v1IDs}
			x := h.execution(t, store, passing, owner, 0)
			admitted := x.ReserveForStart(context.Background())
			if admitted != (mode == "new") || store.admits != 1 || x.ReserveForStart(context.Background()) {
				t.Fatal("reservation repeated or fabricated", mode, admitted)
			}
			out := x.ExecuteReserved(context.Background())
			h.waitParent()
			if mode == "new" {
				if out.Status != "partial" || len(owner.calls) != 7 || store.saves != 1 || h.parent() != "settled" {
					t.Fatal("reserved run did not execute", out)
				}
			} else if out.Status != "unknown" || len(owner.calls) != 0 || store.saves != 0 || h.parent() != "operation_unknown" {
				t.Fatal("existing or unknown reservation dispatched", mode, out)
			}
			_ = x.ExecuteReserved(context.Background())
			_ = x.Execute(context.Background())
			if store.admits != 1 || mode == "new" && len(owner.calls) != 7 || mode != "new" && len(owner.calls) != 0 {
				t.Fatal("attempt replayed", mode)
			}
		})
	}
}

func TestStartWithoutReservationNeverAcquiresPermitLater(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	x := h.execution(t, store, passing, owner, 0)
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" {
		t.Fatal("unreserved run did not refuse", out)
	}
	if x.ReserveForStart(context.Background()) || store.admits != 0 || len(owner.calls) != 0 {
		t.Fatal("unreserved attempt acquired a later permit")
	}
}

func TestReservationJoinsShutdownWithoutExecuting(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	x := h.execution(t, store, passing, owner, 0)
	if !x.ReserveForStart(context.Background()) || h.parent() != "pending_operation" {
		t.Fatal("reservation did not retain gate")
	}
	h.stopParent()
	h.waitParent()
	if h.parent() != "operation_unknown" || len(owner.calls) != 0 || store.saves != 0 {
		t.Fatal("shutdown erased or dispatched reservation")
	}
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
		t.Fatal("shutdown reservation replayed", out)
	}
}

func TestReservationPreflightFailureDoesNotPoisonGate(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	x := h.execution(t, store, func(context.Context) error { return errors.New("unavailable") }, &plannedOwner{ids: v1IDs}, 0)
	if x.ReserveForStart(context.Background()) {
		t.Fatal("failed preflight admitted")
	}
	h.waitParent()
	if h.parent() != "settled" || store.admits != 0 {
		t.Fatal("pre-admission refusal poisoned gate")
	}
}

// reserveAt reserves a new execution with budget and returns it, its
// blocking plan owner and its store.
func reserveAt(t *testing.T, h *harness, budget time.Duration) (*Execution, *blockingOwner) {
	t.Helper()
	owner := &blockingOwner{plannedOwner: &plannedOwner{ids: v1IDs}, entered: make(chan struct{}), release: make(chan struct{})}
	x := h.execution(t, &durableStore{}, passing, owner, budget)
	if !x.ReserveForStart(context.Background()) {
		t.Fatal("reservation refused")
	}
	return x, owner
}

// The reservation holds the parent for exactly its budget, capped at 30 s,
// then fences it unknown without executing.
func TestReservationExpiresAtExactlyItsBudget(t *testing.T) {
	for _, c := range []struct {
		name           string
		budget, expiry time.Duration
	}{
		{"unset", 0, 30 * time.Second},
		{"negative", -time.Second, 30 * time.Second},
		{"over the cap", 31 * time.Second, 30 * time.Second},
		{"at the cap", 30 * time.Second, 30 * time.Second},
		{"smaller", 5 * time.Second, 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, context.Background())
				x, owner := reserveAt(t, h, c.budget)
				time.Sleep(c.expiry - time.Nanosecond)
				synctest.Wait()
				if h.parent() != "pending_operation" {
					t.Fatal("reservation expired early", h.parent())
				}
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				if h.parent() != "operation_unknown" {
					t.Fatal("reservation outlived its budget", h.parent())
				}
				if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
					t.Fatal("expired reservation replayed", out)
				}
			})
		})
	}
}

// Starting the reserved run stops the budget: the run is not cancelled when
// the budget would have elapsed.
func TestReservedRunStopsTheBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		x, owner := reserveAt(t, h, 0)
		done := make(chan selftest.Report, 1)
		go func() { done <- x.ExecuteReserved(context.Background()) }()
		<-owner.entered
		time.Sleep(time.Minute)
		synctest.Wait()
		if h.parent() != "pending_operation" {
			t.Fatal("the budget ended the running parent", h.parent())
		}
		close(owner.release)
		if out := <-done; out.Status != "partial" || len(owner.calls) != 7 || h.parent() != "settled" {
			t.Fatal("the budget cancelled the reserved run", out, owner.calls, h.parent())
		}
	})
}

// A second reserved run while the original runs is unknown at once: it
// neither reads nor writes the durable parent nor runs a step.
func TestExecuteReservedRunsOnceWhileRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		owner := &blockingOwner{plannedOwner: &plannedOwner{ids: v1IDs}, entered: make(chan struct{}), release: make(chan struct{})}
		store := &durableStore{}
		x := h.execution(t, store, passing, owner, 0)
		if !x.ReserveForStart(context.Background()) {
			t.Fatal("reservation refused")
		}
		done := make(chan selftest.Report, 1)
		go func() { done <- x.ExecuteReserved(context.Background()) }()
		<-owner.entered
		if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(out.Steps) != 0 {
			t.Fatal("second reserved run", out)
		}
		store.mu.Lock()
		loads, saves := store.loads, store.saves
		store.mu.Unlock()
		if loads != 1 || saves != 0 {
			t.Fatal("second reserved run touched the durable parent", loads, saves)
		}
		close(owner.release)
		if out := <-done; out.Status != "partial" || store.saves != 1 || len(owner.calls) != 7 {
			t.Fatal("original reserved run", out, store.saves)
		}
	})
}
