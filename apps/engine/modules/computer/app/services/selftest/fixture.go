package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
)

// The fixtures below are test seams for the boot tests that predate this
// package and set or read self-test state directly. They take no Gate, like
// the field accesses they replace, and production code never constructs or
// calls them. They are removed when those tests move next to the
// operations they exercise.

// AttemptFixture is a scratch attempt's state.
type AttemptFixture struct {
	Workspace, Path              string
	Generation                   uint64
	Done                         chan struct{}
	Admitted, Created, Attempted bool
	Engine                       any
}

// Attempt is a new attempt in the fixture's state.
func (f AttemptFixture) Attempt() *Attempt {
	return &Attempt{workspace: f.Workspace, path: f.Path, generation: f.Generation, st: &attempt{done: f.Done, admitted: f.Admitted, created: f.Created, attempted: f.Attempted, engine: f.Engine}}
}

// AttemptFixtureOf reads an attempt's state.
func AttemptFixtureOf(a *Attempt) AttemptFixture {
	f := AttemptFixture{Workspace: a.workspace, Path: a.path, Generation: a.generation}
	if a.st != nil {
		f.Done, f.Admitted, f.Created, f.Attempted, f.Engine = a.st.done, a.st.admitted, a.st.created, a.st.attempted, a.st.engine
	}
	return f
}

// RunFixture is a run's guarded state.
type RunFixture struct {
	Active                                  bool
	CallDone                                chan struct{}
	CleanupStarted                          bool
	FixtureWriteStarted, FixtureEditStarted bool
	FixtureWriteHash                        string
	FixtureFileIdentity                     mutation.DirectoryIdentity
	FixtureFileHash, FixtureOperation       string
	FixtureCustody                          store.ScratchFileCustody
	ScratchCustody                          store.ScratchDirectoryCustody
	ScratchIdentity                         mutation.DirectoryIdentity
}

// RunFixtureOf reads a run's guarded state.
func RunFixtureOf(r *Run) RunFixture {
	return RunFixture{Active: r.active, CallDone: r.callDone, CleanupStarted: r.cleanupStarted,
		FixtureWriteStarted: r.fixtureWriteStarted, FixtureEditStarted: r.fixtureEditStarted, FixtureWriteHash: r.fixtureWriteHash,
		FixtureFileIdentity: r.fixtureFileIdentity, FixtureFileHash: r.fixtureFileHash, FixtureOperation: r.fixtureOperation,
		FixtureCustody: r.fixtureCustody, ScratchCustody: r.scratchCustody, ScratchIdentity: r.scratchIdentity}
}

// EditRun changes a run's guarded state.
func EditRun(r *Run, edit func(*RunFixture)) {
	f := RunFixtureOf(r)
	edit(&f)
	r.active, r.callDone, r.cleanupStarted = f.Active, f.CallDone, f.CleanupStarted
	r.fixtureWriteStarted, r.fixtureEditStarted, r.fixtureWriteHash = f.FixtureWriteStarted, f.FixtureEditStarted, f.FixtureWriteHash
	r.fixtureFileIdentity, r.fixtureFileHash, r.fixtureOperation = f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation
	r.fixtureCustody, r.scratchCustody, r.scratchIdentity = f.FixtureCustody, f.ScratchCustody, f.ScratchIdentity
}

// RunFixtureFor is a run of v's state over operation and workspace, bound
// to ctx, that no operation began; it is not v's current run until
// StateFixture.SetRun. Its cancellation calls onCancel first, when set.
func RunFixtureFor(ctx context.Context, v *Service, operation, workspace string, onCancel func()) *Run {
	bounded, cancel := context.WithCancel(ctx)
	if onCancel != nil {
		inner := cancel
		cancel = func() { onCancel(); inner() }
	}
	return &Run{state: v.s, service: v, operation: operation, workspace: workspace, ctx: bounded, cancel: cancel, stop: func() bool { return true }, released: make(chan struct{})}
}

// StateFixture is a service's guarded state.
type StateFixture struct{ s *state }

// Fixture returns the test seam of v's state.
func FixtureOf(v *Service) StateFixture { return StateFixture{s: v.s} }

// Run is the current run, nil for none.
func (f StateFixture) Run() *Run { return f.s.run }

// SetRun makes run current.
func (f StateFixture) SetRun(run *Run) { f.s.run = run }

// StagePending reports a held stage; SetStagePending holds or clears one.
func (f StateFixture) StagePending() bool        { return f.s.stagePending }
func (f StateFixture) SetStagePending(held bool) { f.s.stagePending = held }

// StageClosed reports stage admission closed; SetStageClosed closes or
// opens it.
func (f StateFixture) StageClosed() bool          { return f.s.stageClosed }
func (f StateFixture) SetStageClosed(closed bool) { f.s.stageClosed = closed }

// SetStageDone sets the held stage's done channel.
func (f StateFixture) SetStageDone(done chan struct{}) { f.s.stageDone = done }

// Preflight is the held standalone preflight; SetPreflight holds or clears it.
func (f StateFixture) Preflight() chan struct{}             { return f.s.preflight }
func (f StateFixture) SetPreflight(preflight chan struct{}) { f.s.preflight = preflight }

// Baseline reports the confirmed staging baseline.
func (f StateFixture) Baseline() bool { return f.s.baseline }

// StageOwnerFunc is a stage owner over one func.
type StageOwnerFunc func(context.Context, func(context.Context, int, port.Root) error) error

// Run calls f.
func (f StageOwnerFunc) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	return f(ctx, use)
}

// SetStageOwner replaces the stage owner a lease lends from.
func SetStageOwner(l *Stage, owner StageOwner) { l.l.owner = owner }

// StageContext is a lease's bounded context.
func StageContext(l *Stage) context.Context { return l.l.ctx }

// AbandonFixture abandons run through the service that began it.
func AbandonFixture(run *Run) error {
	_, err := run.service.AbandonRun(context.Background(), AbandonRunCommand{Run: run})
	return err
}

// Parent is the diagnostic parent's recovery disposition.
func (f StateFixture) Parent() string { return f.s.Parent() }

// SetParentGate replaces the diagnostic parent's Gate. Call it only while
// no operation uses the parent.
func SetParentGate(v *Service, g Gate) { v.s.parent.gate = g }

// SetPlan replaces x's plan with a new one of x's service over owner at
// version. Call it before any operation of x.
func SetPlan(x *Execution, owner PlanOwner, version uint8) {
	x.e.plan = &plan{gate: x.e.v.gate(), owner: owner, version: version}
}

// Registered is the number of durable parents v's registry retains.
func Registered(v *Service) int {
	r := v.s.registry
	r.gate.Lock()
	defer r.gate.Unlock()
	return len(r.entries)
}

// PreflightOf is the preflight x rechecks its caller's authority with.
func PreflightOf(x *Execution) func(context.Context) error { return x.e.preflight }

// PlanOwnerFixture is a plan owner of v over Steps whose Create already
// opened Run, nil for none.
type PlanOwnerFixture struct {
	IDs       testplan.IDs
	Workspace string
	Steps     Steps
	Run       *Run
}

// Owner is the fixture's plan owner.
func (f PlanOwnerFixture) Owner(v *Service) PlanOwner {
	return &planOwner{v: v, steps: f.Steps, workspace: f.Workspace, ids: f.IDs, run: f.Run}
}

// PlanOwnerRun is the run a plan owner's Create opened, nil for none or for
// another owner.
func PlanOwnerRun(owner PlanOwner) *Run {
	if p, ok := owner.(*planOwner); ok {
		return p.run
	}
	return nil
}

// StagedStage is the stage lease of a staged attempt BeginStage returned,
// nil for any other mutation.
func StagedStage(m store.StagedMutation) *Stage {
	if a, ok := m.(*stagedAttempt); ok {
		return a.lease
	}
	return nil
}
