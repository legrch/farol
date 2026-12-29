// Package selftest owns the Computer self-test state that the operation
// ledger guards: the stage gate and its lease, the whole-run fence, the
// standalone scratch preflight and the diagnostic parent. Each critical
// section on that state is one operation of this Service, taken through its
// own view of the ledger. Connector is the self-test over one connector slot:
// it runs the steps between them and asks the owners of the mutations, the
// commands and the workspaces for each effect.
//
// Locks. The ledger Gate (L) guards every field of State and of Run marked
// so, and the self-test part of each scratch record. The parent and each stage
// lease take a Gate of their own from the injected factory. The order is L
// before the parent Gate and L before a shell check's own lock; a stage lease
// releases its Gate before it takes L. No operation claims, waits or calls
// a native or authority owner while L is held, and none takes the root
// claim lock: claims happen inside the view's Admit, after L is released.
package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Gate is one mutual exclusion lock of the service's own.
type Gate interface {
	Lock()
	Unlock()
}

// StageOwner retains the qualified profile for one synchronous staging
// attempt at a time; Run lends the original Computer descriptor and its root
// to use and joins it.
type StageOwner interface {
	Run(context.Context, func(context.Context, int, port.Root) error) error
}

// errDependencies reports a missing dependency.
var errDependencies = errors.New("selftest: missing dependency")

// ErrUnavailable is every refusal of a self-test operation. Callers map it
// to their own closed result; it is never shown on a wire.
var ErrUnavailable = errors.New("selftest: unavailable")

// State is the self-test state the ledger guards. It is built before its
// ledger, whose rules read it through Pending, Parent and Retire. The state
// lives behind one pointer, so every copy of a State is the same state.
type State struct{ s *state }

// state is the self-test state of one Settings mutation owner.
type state struct {
	// Set once by Bind, then read under L.
	baseline bool
	owner    StageOwner
	lifetime context.Context
	// Guarded by L.
	stagePending bool
	stageDone    chan struct{}
	stageClosed  bool
	run          *Run
	preflight    chan struct{} // the standalone original call, approval refresh included
	parent       *parent
	registry     *registry
}

// NewState returns the state of one Settings mutation owner. Its parent
// takes its own Gate from gate.
func NewState(gate func() Gate) (*State, error) {
	if gate == nil {
		return nil, errDependencies
	}
	g, r := gate(), gate()
	if g == nil || r == nil {
		return nil, errDependencies
	}
	return &State{s: &state{parent: &parent{gate: g}, registry: &registry{gate: r}}}, nil
}

// Pending reports a held stage, run or preflight. The ledger calls it with
// L held.
func (s *State) Pending() bool { return s.s.Pending() }

// Parent is the diagnostic parent's recovery disposition. The ledger calls
// it with L held.
func (s *State) Parent() string { return s.s.Parent() }

// Retire abandons a run that admitted nothing, then reports the self-test
// work still held. The ledger calls it once, with L held, when it freezes.
func (s *State) Retire(entry func(string) ledger.Entry) bool { return s.s.Retire(entry) }

func (s *state) Pending() bool {
	return s.stagePending || s.run != nil || s.preflight != nil
}

func (s *state) Parent() string { return s.parent.disposition() }

func (s *state) Retire(entry func(string) ledger.Entry) bool {
	if s.run != nil {
		s.abandon(s.run, entry)
	}
	return s.Pending()
}

// closed reports a stage admission closed or a ledger that admits nothing.
func (s *state) closed(state *ledger.State) bool {
	return s.stageClosed || state.Frozen || state.Draining || state.Reserved || state.Retired != nil
}

// staging reports the stage owner configured and its lifetime live.
func (s *state) staging() bool {
	return s.baseline && s.owner != nil && s.lifetime != nil && s.lifetime.Err() == nil
}

// Dependencies are a Service's ports: its state, its view of the ledger,
// the Gate factory for stage leases and durable parents, the fixed children
// of an original parent that Close joins, the operation ID syntax,
// AfterFunc, which arranges to call f once ctx is done, as
// context.AfterFunc does, and returns its stop, and the Timers that bound a
// reservation and pace a shell check's reads.
type Dependencies struct {
	State      *State
	Ledger     repo.Ledger[*Attempt]
	Gate       func() Gate
	Collectors func(original string) []string
	Valid      func(id string) bool
	AfterFunc  func(ctx context.Context, f func()) (stop func() bool)
	Timers     client.Timers
}

// Service is the self-test owner of one Settings mutation owner. Its
// operations never fail but by refusal: a nil error comes with a result.
type Service struct {
	s          *state
	ledger     repo.Ledger[*Attempt]
	gate       func() Gate
	collectors func(string) []string
	valid      func(string) bool
	after      func(context.Context, func()) func() bool
	timers     client.Timers
}

// New returns the service over its state and ledger view.
func New(d Dependencies) (*Service, error) {
	if d.State == nil || d.State.s == nil || d.Ledger == nil || d.Gate == nil || d.Collectors == nil || d.Valid == nil || d.AfterFunc == nil || d.Timers == nil {
		return nil, errDependencies
	}
	return &Service{s: d.State.s, ledger: d.Ledger, gate: d.Gate, collectors: d.Collectors, valid: d.Valid, after: d.AfterFunc, timers: d.Timers}, nil
}

// Bind sets, once and before any self-test operation, the stage owner of one
// backend lifetime: whether the journal's staging baseline is confirmed, the
// owner, and the lifetime that bounds every stage and run. It cannot be
// refused.
func Bind(v *Service, baseline bool, owner StageOwner, lifetime context.Context) {
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		v.s.baseline, v.s.owner, v.s.lifetime = baseline, owner, lifetime
	})
}
