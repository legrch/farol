package selftest

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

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

// durableParent describes one original durable parent: its binding, the
// repository that records it, the preflight that rechecks the caller's
// authority, the plan owner and version it runs once, and origin, the
// caller's opaque identity of where it was selected. reservedExecution
// compares origin with ==, so it must be comparable. budget bounds a
// reservation's hold; zero, negative or over 30 s means 30 s.
type durableParent struct {
	binding    mutation.SelfTestBinding
	repository repoport.SelfTestRepository
	preflight  func(context.Context) error
	owner      PlanOwner
	version    uint8
	origin     any
	budget     time.Duration
}

// newExecution builds one durable parent. It performs no effect; its
// operations check their own dependencies, so it is refused only without a
// Gate. A nil owner leaves it without a plan, which it never executes.
func (v *Service) newExecution(parent durableParent) (*Execution, error) {
	e := &execution{v: v, gate: v.gate(), binding: parent.binding, repository: parent.repository, preflight: parent.preflight, origin: parent.origin, budget: parent.budget}
	if e.gate == nil {
		return nil, ErrUnavailable
	}
	if parent.owner != nil {
		e.plan = &plan{gate: v.gate(), owner: parent.owner, version: parent.version}
		if e.plan.gate == nil {
			return nil, ErrUnavailable
		}
	}
	return &Execution{e: e}, nil
}

// Binding is the durable parent's binding.
func (x *Execution) Binding() mutation.SelfTestBinding {
	if x == nil || x.e == nil {
		return mutation.SelfTestBinding{}
	}
	return x.e.binding
}

// Execute admits the parent and runs the plan once; a repeat observes the
// original result or reports unknown.
func (x *Execution) Execute(ctx context.Context) selftest.Report {
	if x == nil || x.e == nil {
		return selftest.Report{Status: "unknown"}
	}
	return x.e.execute(ctx)
}

func (d *execution) beginParent(cancel context.CancelFunc) bool {
	out, _ := d.v.BeginParent(context.Background(), BeginParentCommand{OperationID: d.binding.Identity.OperationID, Cancel: cancel})
	return out.Admitted
}

func (d *execution) finishParent(uncertain bool) {
	_, _ = d.v.FinishParent(context.Background(), FinishParentCommand{Uncertain: uncertain})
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
