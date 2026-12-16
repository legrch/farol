package selftest

import (
	"context"
	"errors"
	"strconv"
)

// registryCapacity bounds the durable parents a registry retains.
const registryCapacity = 256

// ErrConflict refuses selecting a durable parent for an operation whose
// retained parent has another binding.
var ErrConflict = errors.New("selftest: conflict")

// registry retains the original in-memory durable parent of each operation
// across duplicate calls. It is bounded and never turns a lost admission
// into a new execution; durable observation after a restart is a separate
// read-only path. Its own Gate guards entries; it is never held while L or
// another Gate is taken.
type registry struct {
	gate    Gate
	entries map[string]*Execution
}

// SelectExecutionCommand offers Execution as the original durable parent of
// its operation.
type SelectExecutionCommand struct{ Execution *Execution }

// SelectExecutionResult is the operation's retained durable parent.
type SelectExecutionResult struct{ Execution *Execution }

// SelectExecution retains Execution as the original durable parent of its
// operation, or returns the parent already retained when its binding is
// identical. It refuses another binding with ErrConflict, and with
// ErrUnavailable an execution without a parent, one another service state
// built, or a new operation once 256 are retained.
func (v *Service) SelectExecution(_ context.Context, cmd SelectExecutionCommand) (*SelectExecutionResult, error) {
	selected := cmd.Execution
	if selected == nil || selected.e == nil || selected.e.v == nil || selected.e.v.s != v.s {
		return nil, ErrUnavailable
	}
	r := v.s.registry
	operation := selected.e.binding.Identity.OperationID
	r.gate.Lock()
	defer r.gate.Unlock()
	if existing := r.entries[operation]; existing != nil {
		if existing.e.binding != selected.e.binding {
			return nil, ErrConflict
		}
		return &SelectExecutionResult{Execution: existing}, nil
	}
	if len(r.entries) >= registryCapacity {
		return nil, ErrUnavailable
	}
	if r.entries == nil {
		r.entries = make(map[string]*Execution)
	}
	r.entries[operation] = selected
	return &SelectExecutionResult{Execution: selected}, nil
}

// ReservedExecutionQuery names the retained durable parent of OperationID
// in Workspace at Generation, a decimal computer generation, selected at
// Origin.
type ReservedExecutionQuery struct {
	OperationID, Workspace, Generation string
	Origin                             any
}

// ReservedExecutionResult is the retained durable parent.
type ReservedExecutionResult struct{ Execution *Execution }

// ReservedExecution returns only the parent this process's original
// selection retained, with a plan, for exactly that operation, workspace,
// generation and origin; Origin compares with ==. A new selection never
// reconstructs it: anything else is ErrUnavailable.
func (v *Service) ReservedExecution(_ context.Context, q ReservedExecutionQuery) (*ReservedExecutionResult, error) {
	r := v.s.registry
	r.gate.Lock()
	defer r.gate.Unlock()
	x := r.entries[q.OperationID]
	if x == nil {
		return nil, ErrUnavailable
	}
	e := x.e
	if e.binding.Identity.OperationID != q.OperationID || e.binding.WorkspaceID != q.Workspace || strconv.FormatUint(e.binding.ComputerGeneration, 10) != q.Generation || e.plan == nil || e.origin != q.Origin {
		return nil, ErrUnavailable
	}
	return &ReservedExecutionResult{Execution: x}, nil
}
