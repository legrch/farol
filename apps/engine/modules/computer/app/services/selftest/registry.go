package selftest

import (
	"errors"
	"strconv"
)

// registryCapacity bounds the durable parents a registry retains.
const registryCapacity = 256

// errConflict refuses selecting a durable parent for an operation whose
// retained parent has another binding.
var errConflict = errors.New("selftest: conflict")

// registry retains the original in-memory durable parent of each operation
// across duplicate calls. It is bounded and never turns a lost admission
// into a new execution; durable observation after a restart is a separate
// read-only path. Its own Gate guards entries; it is never held while L or
// another Gate is taken.
type registry struct {
	gate    Gate
	entries map[string]*Execution
}

// Select retains x as the original durable parent of its operation, or
// returns the parent already retained when its binding is identical. It
// refuses another binding with ErrConflict, and with ErrUnavailable an
// execution without a parent, one another service state built, or a new
// operation once 256 are retained.
func Select(v *Service, x *Execution) (*Execution, error) {
	if x == nil || x.e == nil || x.e.v == nil || x.e.v.s != v.s {
		return nil, ErrUnavailable
	}
	r := v.s.registry
	operation := x.e.binding.Identity.OperationID
	r.gate.Lock()
	defer r.gate.Unlock()
	if existing := r.entries[operation]; existing != nil {
		if existing.e.binding != x.e.binding {
			return nil, errConflict
		}
		return existing, nil
	}
	if len(r.entries) >= registryCapacity {
		return nil, ErrUnavailable
	}
	if r.entries == nil {
		r.entries = make(map[string]*Execution)
	}
	r.entries[operation] = x
	return x, nil
}

// reservedExecution returns only the parent this process's original
// selection retained, with a plan, for exactly that operation, workspace,
// generation (a decimal computer generation) and origin; origin compares with
// ==. A new selection never reconstructs it: anything else is
// ErrUnavailable.
func (v *Service) reservedExecution(operation, workspace, generation string, origin any) (*Execution, error) {
	r := v.s.registry
	r.gate.Lock()
	defer r.gate.Unlock()
	x := r.entries[operation]
	if x == nil {
		return nil, ErrUnavailable
	}
	e := x.e
	if e.binding.Identity.OperationID != operation || e.binding.WorkspaceID != workspace || strconv.FormatUint(e.binding.ComputerGeneration, 10) != generation || e.plan == nil || e.origin != origin {
		return nil, ErrUnavailable
	}
	return x, nil
}
