package selftest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// executionFor is a new durable parent of h's service for operation in
// workspace, selected at origin, with a plan.
func executionFor(t *testing.T, h *harness, operation, workspace string, origin any) *Execution {
	t.Helper()
	binding := testBinding(4)
	binding.Identity.OperationID, binding.WorkspaceID = operation, workspace
	out, err := h.v.NewExecution(context.Background(), NewExecutionCommand{Binding: binding, Repository: &durableStore{}, Preflight: passing, Owner: &plannedOwner{}, Version: 4, Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	return out.Execution
}

func (h *harness) selectExecution(x *Execution) (*Execution, error) {
	out, err := h.v.SelectExecution(context.Background(), SelectExecutionCommand{Execution: x})
	if err != nil {
		return nil, err
	}
	return out.Execution, nil
}

func TestSelectExecutionRetainsTheOriginalOwner(t *testing.T) {
	h := newHarness(t, context.Background())
	results := make(chan *Execution, 12)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			out, err := h.selectExecution(executionFor(t, h, original, "work", "origin"))
			if err != nil {
				t.Error(err)
			}
			results <- out
		})
	}
	wg.Wait()
	close(results)
	var first *Execution
	for out := range results {
		if first == nil {
			first = out
		}
		if out != first {
			t.Fatal("new owner for same operation")
		}
	}
	if out, err := h.selectExecution(executionFor(t, h, original, "other", "origin")); out != nil || !errors.Is(err, ErrConflict) {
		t.Fatal("original rebound", err)
	}
	if out, err := h.selectExecution(nil); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing execution retained", err)
	}
}

func TestSelectExecutionIsBounded(t *testing.T) {
	h := newHarness(t, context.Background())
	operation := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	for n := range registryCapacity {
		if _, err := h.selectExecution(executionFor(t, h, operation(n), "work", "origin")); err != nil {
			t.Fatal("selection refused below the bound", n, err)
		}
	}
	if out, err := h.selectExecution(executionFor(t, h, operation(registryCapacity), "work", "origin")); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("selection past the bound", err)
	}
	if out, err := h.selectExecution(executionFor(t, h, operation(0), "work", "origin")); err != nil || out == nil {
		t.Fatal("retained owner refused at the bound", err)
	}
	if Registered(h.v) != registryCapacity {
		t.Fatal("registry grew past its bound", Registered(h.v))
	}
}

func TestReservedExecutionReturnsOnlyTheOriginalSelection(t *testing.T) {
	h := newHarness(t, context.Background())
	selected, err := h.selectExecution(executionFor(t, h, original, "work", "origin"))
	if err != nil {
		t.Fatal(err)
	}
	query := ReservedExecutionQuery{OperationID: original, Workspace: "work", Generation: "7", Origin: "origin"}
	if out, err := h.v.ReservedExecution(context.Background(), query); err != nil || out.Execution != selected {
		t.Fatal("original selection not found", err)
	}
	for name, edit := range map[string]func(*ReservedExecutionQuery){
		"operation":  func(q *ReservedExecutionQuery) { q.OperationID = other },
		"workspace":  func(q *ReservedExecutionQuery) { q.Workspace = "other" },
		"generation": func(q *ReservedExecutionQuery) { q.Generation = "07" },
		"origin":     func(q *ReservedExecutionQuery) { q.Origin = "elsewhere" },
	} {
		q := query
		edit(&q)
		if out, err := h.v.ReservedExecution(context.Background(), q); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("reserved execution crossed its", name)
		}
	}
	planless, _ := h.v.NewExecution(context.Background(), NewExecutionCommand{Binding: mutation.SelfTestBinding{Identity: mutation.Identity{OperationID: other}, WorkspaceID: "work", ComputerGeneration: 7}, Origin: "origin"})
	if _, err := h.selectExecution(planless.Execution); err != nil {
		t.Fatal(err)
	}
	if out, err := h.v.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: other, Workspace: "work", Generation: "7", Origin: "origin"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("reserved execution without a plan")
	}
}

func TestRegistryIsSharedByStateCopies(t *testing.T) {
	h := newHarness(t, context.Background())
	state := State{s: h.v.s}
	copied := state
	v, err := New(Dependencies{State: &copied, Ledger: h.l, Gate: h.v.gate, Collectors: h.v.collectors, Valid: h.v.valid, AfterFunc: context.AfterFunc, Timers: systemTimers{}})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := h.selectExecution(executionFor(t, h, original, "work", "origin"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := v.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: original, Workspace: "work", Generation: "7", Origin: "origin"}); err != nil || out.Execution != selected {
		t.Fatal("a copy of the State lost the registry")
	}
}

// An execution another service state built is neither registered nor
// recovered here, while services sharing one State select and recover the
// same original.
func TestSelectExecutionRefusesAForeignExecution(t *testing.T) {
	h, other := newHarness(t, context.Background()), newHarness(t, context.Background())
	foreign := executionFor(t, other, original, "work", "origin")
	if out, err := h.v.SelectExecution(context.Background(), SelectExecutionCommand{Execution: foreign}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a foreign execution was registered", out, err)
	}
	if out, err := h.v.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: original, Workspace: "work", Generation: "7", Origin: "origin"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a foreign execution was recovered", out, err)
	}
	if out, err := h.v.SelectExecution(context.Background(), SelectExecutionCommand{Execution: &Execution{e: &execution{binding: testBinding(4)}}}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("an execution without a service was registered", out, err)
	}
	copied := State{s: h.v.s}
	shared, err := New(Dependencies{State: &copied, Ledger: h.l, Gate: h.v.gate, Collectors: h.v.collectors, Valid: h.v.valid, AfterFunc: context.AfterFunc, Timers: systemTimers{}})
	if err != nil {
		t.Fatal(err)
	}
	own := executionFor(t, h, original, "work", "origin")
	selected, err := shared.SelectExecution(context.Background(), SelectExecutionCommand{Execution: own})
	if err != nil || selected.Execution != own {
		t.Fatal("a service sharing the State refused its execution", err)
	}
	if out, err := h.v.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: original, Workspace: "work", Generation: "7", Origin: "origin"}); err != nil || out.Execution != own {
		t.Fatal("the shared original was not recovered", err)
	}
	if out, err := other.v.ReservedExecution(context.Background(), ReservedExecutionQuery{OperationID: original, Workspace: "work", Generation: "7", Origin: "origin"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("another state recovered this original", out, err)
	}
}
