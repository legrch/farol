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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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

// ErrDependencies reports a missing dependency.
var ErrDependencies = errors.New("selftest: missing dependency")

// ErrUnavailable is every refusal of a self-test operation. Callers map it
// to their own closed result; it is never shown on a wire.
var ErrUnavailable = errors.New("selftest: unavailable")

// State is the self-test state the ledger guards. It is built before its
// ledger, whose rules read it through Pending, Parent and Retire. The state
// lives behind one pointer, so every copy of a State is the same state.
type State struct{ s *state }

// state is the self-test state of one Settings mutation owner.
type state struct {
	// Set once by Configure, then read under L.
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
		return nil, ErrDependencies
	}
	g, r := gate(), gate()
	if g == nil || r == nil {
		return nil, ErrDependencies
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
		return nil, ErrDependencies
	}
	return &Service{s: d.State.s, ledger: d.Ledger, gate: d.Gate, collectors: d.Collectors, valid: d.Valid, after: d.AfterFunc, timers: d.Timers}, nil
}

// ConfigureCommand selects the stage owner of one backend lifetime: whether
// the journal's staging baseline is confirmed, the owner, and the lifetime
// that bounds every stage and run.
type ConfigureCommand struct {
	Baseline bool
	Owner    StageOwner
	Lifetime context.Context
}

// ConfigureResult is empty: configuration cannot be refused.
type ConfigureResult struct{}

// Configure sets the stage owner once, before any self-test operation.
func (v *Service) Configure(_ context.Context, cmd ConfigureCommand) (*ConfigureResult, error) {
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		v.s.baseline, v.s.owner, v.s.lifetime = cmd.Baseline, cmd.Owner, cmd.Lifetime
	})
	return &ConfigureResult{}, nil
}

// OwnsQuery asks whether Run owns admission now.
type OwnsQuery struct{ Run *Run }

// OwnsResult reports whether the run owns admission.
type OwnsResult struct{ Owns bool }

// Owns reports, with L held, whether run may admit one more attempt of its
// own: it is the current run, inside one of its calls, live and not yet
// cleaning up, and no stage or preflight is held. The connector process and
// mutation services call it inside their Decide; it never takes L.
func (v *Service) Owns(_ context.Context, q OwnsQuery) (*OwnsResult, error) {
	s, run := v.s, q.Run
	return &OwnsResult{Owns: run != nil && s.run == run && run.state == s && run.active && run.ctx.Err() == nil && !run.cleanupStarted && !s.stagePending && !s.stageClosed && s.preflight == nil}, nil
}

// ownerOf is the run an operation's record keeps, nil for none.
func ownerOf(h repo.LedgerHeld[*Attempt], id string) (owner *ledger.RunToken) {
	h.Records()(func(key string, _ ledger.Entry, o *ledger.RunToken) bool {
		if key == id {
			owner = o
			return false
		}
		return true
	})
	return owner
}

// priorsEligible reports every record but skip eligible for staging beside.
func priorsEligible(h repo.LedgerHeld[*Attempt], skip string) bool {
	eligible := true
	h.Records()(func(id string, e ledger.Entry, _ *ledger.RunToken) bool {
		if id != skip && !ledger.StagingEligible(e) {
			eligible = false
		}
		return eligible
	})
	return eligible
}

// own reads run's own scratch record and reports it a durably created,
// settled scratch creation of run. The caller holds L.
func own(h repo.LedgerHeld[*Attempt], run *Run) (*Attempt, ledger.Entry, bool) {
	a, _ := h.Attempt(run.operation)
	e := h.Entry(run.operation)
	return a, e, a != nil && e.Edit != nil && a.st.created && ownerOf(h, run.operation) == run.Owner() && e.Phase == ledger.Settled
}

// current reports run as this state's current run. The caller holds L.
func (s *state) current(run *Run) bool { return run != nil && s.run == run && run.state == s }

// fenced reports run current, idle, live and not cleaning up, with no stage
// held and the ledger admitting. The caller holds L.
func (s *state) fenced(h repo.LedgerHeld[*Attempt], run *Run) bool {
	return run != nil && s.run == run && run.state == s && !run.active && !run.cleanupStarted && run.ctx.Err() == nil && !s.stagePending && !s.closed(h.State())
}

// scratchHeld reports the run's scratch directory custody kept.
func (r *Run) scratchHeld() bool {
	return r.scratchCustody != nil && r.scratchIdentity.Valid()
}

// scratchPath is the run's own scratch path.
func (r *Run) scratchPath() string { return mutation.ScratchPath(r.operation) }
