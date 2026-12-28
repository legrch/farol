package selftest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ledgerDouble is one root's operation ledger for scratch attempts: one
// gate, a record per operation and the ledger state. Its claim runs after
// the gate is released, as the real view's does.
type ledgerDouble struct {
	gate           sync.Mutex
	state          ledger.State
	records        map[string]*recordDouble
	claims         []string
	claimUnderGate bool
	// claimErr is the error of every claim after an admitted insert.
	claimErr error
	// decide, when set, runs with the gate held before an admission's Decide.
	decide func()
}

type recordDouble struct {
	attempt          *Attempt
	pending, settled bool
	failure          error
	owner            *ledger.RunToken
	process          *ledger.Process
}

// systemTimers are the runtime's timers; inside a synctest bubble they
// follow its fake clock.
type systemTimers struct{}

func (systemTimers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	return t.C, t.Stop
}
func (systemTimers) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

func newLedgerDouble() *ledgerDouble { return &ledgerDouble{records: map[string]*recordDouble{}} }

func (l *ledgerDouble) Admit(_ context.Context, a repo.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.With(func(held repo.LedgerHeld[*Attempt]) {
		if l.decide != nil {
			l.decide()
		}
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &recordDouble{attempt: a.Attempt, pending: true, owner: a.Owner}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	if l.gate.TryLock() {
		l.gate.Unlock()
	} else {
		l.claimUnderGate = true
	}
	l.claims = append(l.claims, a.OperationID)
	return ledger.Admitted, l.claimErr
}

func (l *ledgerDouble) With(fn func(repo.LedgerHeld[*Attempt])) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn(ledgerHeld{l})
}

type ledgerHeld struct{ l *ledgerDouble }

func (h ledgerHeld) Attempt(id string) (*Attempt, bool) {
	r := h.l.records[id]
	if r == nil {
		return nil, false
	}
	return r.attempt, true
}
func (h ledgerHeld) Entry(id string) ledger.Entry {
	r := h.l.records[id]
	if r == nil {
		return ledger.Entry{Missing: true}
	}
	entry := ledger.Entry{Phase: ledger.PhaseOf(r.pending, r.settled), Process: r.process, Failed: r.failure != nil}
	if a := r.attempt; a != nil {
		entry.Scratch = true
		entry.Edit = &ledger.Edit{Workspace: a.workspace, Path: a.path, Generation: a.generation}
	}
	return entry
}
func (h ledgerHeld) Failure(id string) error { return h.l.records[id].failure }
func (h ledgerHeld) Finish(id string, o ledger.Outcome) {
	r := h.l.records[id]
	r.failure, r.pending, r.settled = o.Failure, false, o.Settled
}
func (h ledgerHeld) Fail(id string, err error)      { h.l.records[id].failure = err }
func (h ledgerHeld) Settle(id string, settled bool) { h.l.records[id].settled = settled }
func (h ledgerHeld) State() *ledger.State           { return &h.l.state }
func (h ledgerHeld) ScratchPending() bool           { return false }
func (h ledgerHeld) Len() int                       { return len(h.l.records) }
func (h ledgerHeld) Records() func(func(string, ledger.Entry, *ledger.RunToken) bool) {
	return func(yield func(string, ledger.Entry, *ledger.RunToken) bool) {
		for id, r := range h.l.records {
			if !yield(id, h.Entry(id), r.owner) {
				return
			}
		}
	}
}
func (h ledgerHeld) Attempts() func(func(string, *Attempt) bool) {
	return func(yield func(string, *Attempt) bool) {
		for id, r := range h.l.records {
			if r.attempt != nil && !yield(id, r.attempt) {
				return
			}
		}
	}
}
func (h ledgerHeld) Entries() ledger.Entries {
	return func(yield func(ledger.Entry) bool) {
		for id := range h.l.records {
			if !yield(h.Entry(id)) {
				return
			}
		}
	}
}

const (
	original = "00000000-0000-4000-8000-000000000001"
	other    = "00000000-0000-4000-8000-000000000002"
)

type ownerDouble struct{ runs int }

func (o *ownerDouble) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	o.runs++
	return use(ctx, 1, port.Root{})
}

// harness is a configured service over a ledger double, its collectors
// those of collect.
type harness struct {
	l       *ledgerDouble
	v       *Service
	owner   *ownerDouble
	collect map[string][]string
}

func newHarness(t *testing.T, lifetime context.Context) *harness {
	t.Helper()
	h := &harness{l: newLedgerDouble(), owner: &ownerDouble{}, collect: map[string][]string{}}
	gate := func() Gate { return &sync.Mutex{} }
	state, err := NewState(gate)
	if err != nil {
		t.Fatal(err)
	}
	h.v, err = New(Dependencies{State: state, Ledger: h.l, Gate: gate, Collectors: func(id string) []string { return h.collect[id] }, Valid: func(id string) bool { return id != "" }, AfterFunc: context.AfterFunc, Timers: systemTimers{}})
	if err != nil {
		t.Fatal(err)
	}
	h.configure(true, h.owner, lifetime)
	return h
}

func (h *harness) configure(baseline bool, owner StageOwner, lifetime context.Context) {
	if _, err := h.v.Configure(context.Background(), ConfigureCommand{Baseline: baseline, Owner: owner, Lifetime: lifetime}); err != nil {
		panic(err)
	}
}

// begin opens a run over original in work.
func (h *harness) begin(t *testing.T) *Run {
	t.Helper()
	out, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	return out.Run
}

// owns reports whether run owns admission, with the ledger gate held.
func (h *harness) owns(run *Run) (owns bool) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		out, _ := h.v.Owns(context.Background(), OwnsQuery{Run: run})
		owns = out.Owns
	})
	return owns
}

// created is a run whose scratch creation completed durably, settled with
// its engine, and whose scratch directory custody it keeps.
func (h *harness) created(t *testing.T, custody store.ScratchDirectoryCustody) *Run {
	t.Helper()
	run := h.begin(t)
	call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	h.admit(t, run, original)
	_, _ = h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: &struct{}{}, Settled: true, Created: true})
	_, _ = h.v.KeepScratchCustody(context.Background(), KeepScratchCustodyCommand{Run: run, Custody: custody, Identity: identity})
	call.End()
	return run
}

var identity = mutation.DirectoryIdentity{Device: "1", Inode: "2"}

type custodyDouble struct {
	name string
	log  *[]string
}

func (c custodyDouble) Check(mutation.DirectoryIdentity) error { return nil }
func (c custodyDouble) Close() error                           { *c.log = append(*c.log, c.name); return nil }

// admit inserts the pending scratch record of id, of run when set.
// attempt is a new attempt of h's service for id's scratch path.
func (h *harness) attempt(id string) *Attempt {
	out, _ := h.v.NewAttempt(context.Background(), NewAttemptCommand{Workspace: "work", Path: mutation.ScratchPath(id), Generation: 1})
	return out.Attempt
}

func (h *harness) admit(t *testing.T, run *Run, id string) *Attempt {
	t.Helper()
	a := h.attempt(id)
	if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{Run: run, OperationID: id, Attempt: a}); err != nil || !out.Admitted {
		t.Fatal("scratch not admitted", err)
	}
	return a
}

func TestNewRequiresEveryDependency(t *testing.T) {
	if _, err := NewState(nil); !errors.Is(err, ErrDependencies) {
		t.Fatal("state without a gate factory", err)
	}
	if _, err := NewState(func() Gate { return nil }); !errors.Is(err, ErrDependencies) {
		t.Fatal("state without a gate", err)
	}
	state, _ := NewState(func() Gate { return &sync.Mutex{} })
	full := Dependencies{State: state, Ledger: newLedgerDouble(), Gate: func() Gate { return &sync.Mutex{} }, Collectors: func(string) []string { return nil }, Valid: func(string) bool { return true }, AfterFunc: context.AfterFunc, Timers: systemTimers{}}
	if _, err := New(full); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Dependencies){
		"state": func(d *Dependencies) { d.State = nil }, "ledger": func(d *Dependencies) { d.Ledger = nil },
		"gate": func(d *Dependencies) { d.Gate = nil }, "collectors": func(d *Dependencies) { d.Collectors = nil },
		"valid": func(d *Dependencies) { d.Valid = nil }, "after": func(d *Dependencies) { d.AfterFunc = nil },
		"timers": func(d *Dependencies) { d.Timers = nil },
	} {
		d := full
		edit(&d)
		if _, err := New(d); !errors.Is(err, ErrDependencies) {
			t.Fatal("missing dependency accepted", name)
		}
	}
}

func TestConfigureSelectsTheStageOwner(t *testing.T) {
	h := newHarness(t, context.Background())
	h.configure(false, h.owner, context.Background())
	if run, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: original, Workspace: "work"}); run != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("run admitted without the staging baseline")
	}
	h.configure(true, nil, context.Background())
	if run, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: original, Workspace: "work"}); run != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("run admitted without a stage owner")
	}
	h.configure(true, h.owner, context.Background())
	if h.begin(t) == nil {
		t.Fatal("configured run refused")
	}
}

func TestOwnsOnlyInsideTheCurrentRunsCall(t *testing.T) {
	h := newHarness(t, context.Background())
	if h.owns(nil) {
		t.Fatal("no run owns admission")
	}
	run := h.begin(t)
	if h.owns(run) {
		t.Fatal("idle run owns admission")
	}
	call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !h.owns(run) {
		t.Fatal("active run does not own admission")
	}
	h.v.s.stagePending = true
	if h.owns(run) {
		t.Fatal("run owns admission beside a held stage")
	}
	h.v.s.stagePending = false
	other := newHarness(t, context.Background())
	if out, _ := other.v.Owns(context.Background(), OwnsQuery{Run: run}); out.Owns {
		t.Fatal("run owns another service's admission")
	}
	call.End()
}

func TestRetireAbandonsAnIdleRunAndReportsHeldWork(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	held := true
	h.l.With(func(l repo.LedgerHeld[*Attempt]) { held = h.v.s.Retire(l.Entry) })
	if held {
		t.Fatal("idle run kept retirement busy")
	}
	select {
	case <-run.Released():
	default:
		t.Fatal("retirement kept an idle run")
	}
	h = newHarness(t, context.Background())
	h.admit(t, nil, original)
	if _, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original}); err != nil {
		t.Fatal(err)
	}
	h.l.With(func(l repo.LedgerHeld[*Attempt]) { held = h.v.s.Retire(l.Entry) })
	if !held {
		t.Fatal("held stage retired clean")
	}
}

func TestFencedStepsRefuseBesideAHeldStageOrClosedLedger(t *testing.T) {
	for name, edit := range map[string]func(*harness){
		"stage held":   func(h *harness) { h.v.s.stagePending = true },
		"stage closed": func(h *harness) { h.v.s.stageClosed = true },
		"frozen":       func(h *harness) { h.l.state.Frozen = true },
	} {
		h := newHarness(t, context.Background())
		run := h.created(t, custodyDouble{"directory", new([]string)})
		EditRun(run, func(f *RunFixture) {
			f.FixtureCustody, f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation, f.FixtureEditStarted = custodyDouble{"file", new([]string)}, identity, "after", "edit", true
		})
		edit(h)
		if out, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("file step admitted", name)
		}
		if out, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "after"}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("read step admitted", name)
		}
		if out, err := h.v.BeginShell(context.Background(), BeginShellCommand{Run: run, Claim: func() bool { return true }}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("shell step admitted", name)
		}
		if out, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("cleanup admitted", name)
		}
	}
}

func TestNewRefusesAStateNewStateDidNotBuild(t *testing.T) {
	gate := func() Gate { return &sync.Mutex{} }
	if _, err := New(Dependencies{State: &State{}, Ledger: newLedgerDouble(), Gate: gate, Collectors: func(string) []string { return nil }, Valid: func(string) bool { return true }, AfterFunc: context.AfterFunc, Timers: systemTimers{}}); !errors.Is(err, ErrDependencies) {
		t.Fatal("service over a State NewState did not build", err)
	}
}

func TestStateCopiesShareOneState(t *testing.T) {
	gate := func() Gate { return &sync.Mutex{} }
	state, err := NewState(gate)
	if err != nil {
		t.Fatal(err)
	}
	copied := *state
	l := newLedgerDouble()
	v, err := New(Dependencies{State: &copied, Ledger: l, Gate: gate, Collectors: func(string) []string { return nil }, Valid: func(id string) bool { return id != "" }, AfterFunc: context.AfterFunc, Timers: systemTimers{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Configure(context.Background(), ConfigureCommand{Baseline: true, Owner: &ownerDouble{}, Lifetime: context.Background()}); err != nil {
		t.Fatal(err)
	}
	out, err := v.BeginRun(context.Background(), BeginRunCommand{OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	l.With(func(h repo.LedgerHeld[*Attempt]) {
		if !state.Pending() {
			t.Error("the original State missed the run its copy began")
		}
		if state.Retire(h.Entry) || copied.Pending() {
			t.Error("retiring the original State kept the copy's run")
		}
	})
	select {
	case <-out.Run.Released():
	default:
		t.Fatal("retired run not released")
	}
}
