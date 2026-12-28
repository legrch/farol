package selftest

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// maximumReservation bounds how long a reservation holds the diagnostic
// parent before its run starts.
const maximumReservation = 30 * time.Second

// Execution is the original durable diagnostic parent of one self-test. It
// admits the parent before invoking the plan, including its authority
// refresh. An existing Prepared record is observation, never permission to
// dispatch any child. A failed Save is not retried. Every copy of an
// Execution is the same execution: its state lives behind one pointer.
type Execution struct{ e *execution }

// execution is an Execution's state. Its own Gate guards every field marked
// so; it is never held while the parent's Gate or L is taken.
type execution struct {
	v          *Service
	gate       Gate
	binding    mutation.SelfTestBinding
	repository repoport.SelfTestRepository
	preflight  func(context.Context) error
	plan       *plan
	origin     any
	budget     time.Duration
	// Guarded by gate.
	started, finished                                              bool
	markerAttempted, markerAdmitted                                bool
	reservationAttempted, reservationAdmitted, reservationConsumed bool
	reservationRunning                                             bool
	reservationMayExist                                            bool
	reservationFinished                                            bool
	reservationContext                                             context.Context
	reservationCancel                                              context.CancelFunc
	reservationStop                                                func() bool
	result                                                         selftest.Report
	// Written only by the one call that owns the parent.
	uncertain bool
}

// NewExecutionCommand describes one original durable parent: its binding,
// the repository that records it, the preflight that rechecks the caller's
// authority, the plan owner and version it runs once, and Origin, the
// caller's opaque identity of where it was selected. ReservedExecution
// compares Origin with ==, so it must be comparable. Budget bounds a
// reservation's hold; zero, negative or over 30 s means 30 s.
type NewExecutionCommand struct {
	Binding    mutation.SelfTestBinding
	Repository repoport.SelfTestRepository
	Preflight  func(context.Context) error
	Owner      PlanOwner
	Version    uint8
	Origin     any
	Budget     time.Duration
}

// NewExecutionResult is the new execution.
type NewExecutionResult struct{ Execution *Execution }

// NewExecution builds one durable parent. It performs no effect; its
// operations check their own dependencies, so it is refused only without a
// Gate. A nil Owner leaves it without a plan, which it never executes.
func (v *Service) NewExecution(_ context.Context, cmd NewExecutionCommand) (*NewExecutionResult, error) {
	e := &execution{v: v, gate: v.gate(), binding: cmd.Binding, repository: cmd.Repository, preflight: cmd.Preflight, origin: cmd.Origin, budget: cmd.Budget}
	if e.gate == nil {
		return nil, ErrUnavailable
	}
	if cmd.Owner != nil {
		e.plan = &plan{gate: v.gate(), owner: cmd.Owner, version: cmd.Version}
		if e.plan.gate == nil {
			return nil, ErrUnavailable
		}
	}
	return &NewExecutionResult{Execution: &Execution{e: e}}, nil
}

// Binding is the durable parent's binding.
func (x *Execution) Binding() mutation.SelfTestBinding {
	if x == nil || x.e == nil {
		return mutation.SelfTestBinding{}
	}
	return x.e.binding
}

// AdmitMarker admits the live marker permit of this execution. A restored
// marker is never a permit, and closing the runtime joins this original
// journal operation.
func (x *Execution) AdmitMarker(ctx context.Context, repo repoport.SelfTestMarkerRepository) bool {
	if x == nil || x.e == nil {
		return false
	}
	return x.e.admitMarker(ctx, repo)
}

// HasLiveMarker reports the marker permit admitted by AdmitMarker.
func (x *Execution) HasLiveMarker() bool {
	if x == nil || x.e == nil {
		return false
	}
	d := x.e
	d.gate.Lock()
	defer d.gate.Unlock()
	return d.markerAdmitted
}

// Execute admits the parent and runs the plan once; a repeat observes the
// original result or reports unknown.
func (x *Execution) Execute(ctx context.Context) selftest.Report {
	if x == nil || x.e == nil {
		return selftest.Report{Status: "unknown"}
	}
	return x.e.execute(ctx)
}

// ReserveForStart records the parent once before the host dispatches the
// effect. Only this live owner gets a single in-memory permit; an existing
// Prepared record, including one from a prior process, is never a permit.
func (x *Execution) ReserveForStart(ctx context.Context) bool {
	if x == nil || x.e == nil {
		return false
	}
	return x.e.reserveForStart(ctx)
}

// ExecuteReserved consumes the permit before any gate or journal work. A
// missed acknowledgement or reconstructed owner cannot dispatch the run.
func (x *Execution) ExecuteReserved(ctx context.Context) selftest.Report {
	if x == nil || x.e == nil {
		return selftest.Report{Status: "unknown"}
	}
	return x.e.executeReserved(ctx)
}

func (d *execution) beginParent(cancel context.CancelFunc) bool {
	out, _ := d.v.BeginParent(context.Background(), BeginParentCommand{OperationID: d.binding.Identity.OperationID, Cancel: cancel})
	return out.Admitted
}

func (d *execution) finishParent(uncertain bool) {
	_, _ = d.v.FinishParent(context.Background(), FinishParentCommand{Uncertain: uncertain})
}

func (d *execution) admitMarker(ctx context.Context, repo repoport.SelfTestMarkerRepository) bool {
	if ctx == nil || ctx.Err() != nil || repo == nil || d.preflight == nil || !d.binding.Valid() {
		return false
	}
	d.gate.Lock()
	if d.markerAttempted || d.started || d.reservationAttempted {
		d.gate.Unlock()
		return false
	}
	d.markerAttempted = true
	d.gate.Unlock()
	bounded, cancel := context.WithCancel(ctx)
	if !d.beginParent(cancel) {
		cancel()
		return false
	}
	uncertain := false
	released := false
	defer func() {
		cancel()
		if !released {
			d.finishParent(uncertain)
		}
	}()
	if d.preflight(bounded) != nil {
		return false
	}
	marker, err := mutation.RestoreSelfTestMarker(d.binding, mutation.SelfTestMarkerSelected)
	if err != nil {
		return false
	}
	uncertain = true
	result, err := repo.AdmitSelfTestMarker(bounded, marker)
	if err != nil || result.Status != repoport.MutationAdmitted || result.Record == nil || result.Record.Binding() != d.binding || result.Record.Phase() != mutation.SelfTestMarkerSelected || bounded.Err() != nil || d.preflight(bounded) != nil {
		return false
	}
	publish := func() { d.gate.Lock(); d.markerAdmitted = true; d.gate.Unlock() }
	out, _ := d.v.FinishMarker(bounded, FinishMarkerCommand{Publish: publish})
	if !out.Published {
		return false
	}
	released = true
	uncertain = false
	return true
}

func (d *execution) execute(ctx context.Context) selftest.Report {
	unknown := selftest.Report{Status: "unknown"}
	if ctx == nil || ctx.Err() != nil || d.repository == nil || d.preflight == nil || d.plan == nil || !d.binding.Valid() {
		return unknown
	}
	d.gate.Lock()
	if d.started || d.reservationAttempted {
		if d.finished {
			unknown = d.result.Copy()
		}
		d.gate.Unlock()
		return unknown
	}
	d.started = true
	d.gate.Unlock()
	bounded, cancel := context.WithCancel(ctx)
	if !d.beginParent(cancel) {
		cancel()
		d.gate.Lock()
		d.result, d.finished = unknown, true
		d.gate.Unlock()
		return unknown
	}
	out := d.executeOnce(bounded)
	cancel()
	d.finishParent(d.uncertain)
	d.gate.Lock()
	d.result, d.finished = out.Copy(), true
	d.gate.Unlock()
	return out.Copy()
}

func (d *execution) executeOnce(ctx context.Context) selftest.Report {
	unknown := selftest.Report{Status: "unknown"}
	if d.preflight(ctx) != nil {
		return unknown
	}
	prepared, err := mutation.RestoreSelfTest(d.binding, mutation.Prepared, nil)
	if err != nil {
		return unknown
	}
	d.uncertain = true
	admission, err := d.repository.AdmitSelfTest(ctx, prepared)
	if err != nil || admission.Record == nil || admission.Record.Binding() != d.binding {
		return unknown
	}
	if admission.Status == repoport.MutationExisting {
		if admission.Record.Phase() == mutation.Completed || admission.Record.Phase() == mutation.Failed {
			d.uncertain = false
		}
		return selftest.ReportOf(admission.Record)
	}
	if admission.Status != repoport.MutationAdmitted || admission.Record.Phase() != mutation.Prepared {
		return unknown
	}
	return d.executePrepared(ctx)
}

// reservation is the hold's budget: at most 30 s, and 30 s when unset.
func (d *execution) reservation() time.Duration {
	budget := d.budget
	if budget <= 0 || budget > maximumReservation {
		budget = maximumReservation
	}
	return budget
}

func (d *execution) reserveForStart(ctx context.Context) bool {
	if ctx == nil || ctx.Err() != nil || d.repository == nil || d.preflight == nil || d.plan == nil || !d.binding.Valid() {
		return false
	}
	d.gate.Lock()
	if d.reservationAttempted || d.reservationConsumed || d.started {
		d.gate.Unlock()
		return false
	}
	d.reservationAttempted = true
	d.gate.Unlock()
	budget := d.reservation()
	hold, cancelHold := context.WithCancel(context.Background())
	if !d.beginParent(cancelHold) {
		cancelHold()
		return false
	}
	d.gate.Lock()
	d.reservationContext, d.reservationCancel = hold, cancelHold
	expired, stopTimer := d.v.timers.Timer(budget)
	d.reservationStop = stopTimer
	d.gate.Unlock()
	go func() {
		select {
		case <-expired:
			cancelHold()
		case <-hold.Done():
		}
	}()
	done := make(chan struct{})
	d.v.after(hold, func() {
		<-done
		d.gate.Lock()
		running := d.reservationRunning
		uncertain := d.reservationMayExist
		if d.reservationStop != nil {
			d.reservationStop()
		}
		if !running {
			d.started, d.reservationConsumed = true, true
		}
		d.gate.Unlock()
		if !running {
			d.finishReservation(uncertain)
		}
	})
	defer close(done)
	bounded, cancel := context.WithCancel(ctx)
	stop := d.v.after(hold, cancel)
	defer func() { stop(); cancel() }()
	if d.preflight(bounded) != nil {
		cancelHold()
		return false
	}
	prepared, err := mutation.RestoreSelfTest(d.binding, mutation.Prepared, nil)
	if err != nil {
		cancelHold()
		return false
	}
	d.gate.Lock()
	d.reservationMayExist = true
	d.gate.Unlock()
	admission, err := d.repository.AdmitSelfTest(bounded, prepared)
	if err != nil || admission.Status != repoport.MutationAdmitted || admission.Record == nil || admission.Record.Binding() != d.binding || admission.Record.Phase() != mutation.Prepared || bounded.Err() != nil || d.preflight(bounded) != nil {
		cancelHold()
		return false
	}
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.started || d.reservationConsumed || hold.Err() != nil || bounded.Err() != nil {
		cancelHold()
		return false
	}
	d.reservationAdmitted = true
	return true
}

// finishReservation ends the reservation's parent once.
func (d *execution) finishReservation(uncertain bool) {
	d.gate.Lock()
	finished := d.reservationFinished
	d.reservationFinished = true
	d.gate.Unlock()
	if !finished {
		d.finishParent(uncertain)
	}
}

func (d *execution) executeReserved(ctx context.Context) selftest.Report {
	unknown := selftest.Report{Status: "unknown"}
	d.gate.Lock()
	if d.reservationConsumed || d.started {
		d.gate.Unlock()
		return unknown
	}
	d.reservationConsumed, d.started = true, true
	if !d.reservationAdmitted || ctx == nil || ctx.Err() != nil || d.repository == nil || d.preflight == nil || d.plan == nil || !d.binding.Valid() || d.reservationContext == nil || d.reservationContext.Err() != nil {
		cancel := d.reservationCancel
		d.gate.Unlock()
		if cancel != nil {
			cancel()
		}
		return unknown
	}
	d.reservationRunning = true
	if d.reservationStop != nil {
		d.reservationStop()
	}
	hold, cancelHold := d.reservationContext, d.reservationCancel
	d.gate.Unlock()
	bounded, cancel := context.WithCancel(ctx)
	stop := d.v.after(hold, cancel)
	d.uncertain = true
	if d.preflight(bounded) == nil {
		original, err := d.repository.LoadSelfTest(bounded, d.binding)
		if err == nil && original != nil && original.Binding() == d.binding && original.Phase() == mutation.Prepared {
			unknown = d.executePrepared(bounded)
		}
	}
	stop()
	cancel()
	cancelHold()
	d.finishReservation(d.uncertain)
	d.gate.Lock()
	d.result, d.finished = unknown.Copy(), true
	d.gate.Unlock()
	return unknown.Copy()
}

func (d *execution) executePrepared(ctx context.Context) selftest.Report {
	out := d.plan.execute(ctx)
	result := mutation.SelfTestResult{Status: out.Status, Steps: make([]mutation.SelfTestStep, 0, len(out.Steps))}
	phase := mutation.OutcomeUnknown
	if out.Status == "partial" {
		phase = mutation.Completed
	}
	if out.Status == "fail" {
		phase, result.Status = mutation.Failed, "failed"
	}
	for _, step := range out.Steps {
		result.Steps = append(result.Steps, mutation.SelfTestStep{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
	}
	terminal, err := mutation.RestoreSelfTest(d.binding, phase, &result)
	if err != nil || d.repository.SaveSelfTest(ctx, terminal) != nil {
		out.Status = "unknown"
		return out
	}
	if phase != mutation.OutcomeUnknown {
		d.uncertain = false
	}
	return out
}
