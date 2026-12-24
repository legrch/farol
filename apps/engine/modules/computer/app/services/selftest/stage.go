package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Stage is one staging attempt's admission gate, held until Release. Native
// use is synchronous and one-shot; cancellation never releases the gate.
// Every copy of a Stage is the same lease: its state lives behind one
// shared pointer, so a copy can neither run nor release it a second time.
type Stage struct{ l *lease }

// lease is a Stage's one-shot state.
type lease struct {
	gate        Gate
	v           *Service
	owner       StageOwner
	ctx         context.Context
	cancel      context.CancelFunc
	stop        func() bool
	gateDone    chan struct{}
	runDone     chan struct{} // guarded by gate
	releaseDone chan struct{} // guarded by gate
	releasing   bool          // guarded by gate
}

// BeginStageCommand reserves the gate for the original admitted scratch
// attempt of OperationID; Workspace, when set, must be its workspace.
type BeginStageCommand struct {
	OperationID, Workspace string
}

// BeginStageResult is the reserved stage lease.
type BeginStageResult struct{ Stage *Stage }

// BeginStage only reserves the gate. It does not authorize, admit or execute
// a mutation: the caller must already own the original admitted attempt, a
// pending scratch record never staged before, without a process, at its own
// scratch path, and of the current run if it has one. Every other record
// must be eligible for staging beside it.
func (v *Service) BeginStage(ctx context.Context, cmd BeginStageCommand) (*BeginStageResult, error) {
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(mutation.ScratchPath(cmd.OperationID)) || cmd.Workspace != "" && !mutation.Identifier(cmd.Workspace, 120) {
		return nil, ErrUnavailable
	}
	gate := v.gate()
	if gate == nil {
		return nil, ErrUnavailable
	}
	s := v.s
	var held *Stage
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.staging() || s.stagePending || s.closed(h.State()) || ctx.Err() != nil {
			return
		}
		own, _ := h.Attempt(cmd.OperationID)
		entry := h.Entry(cmd.OperationID)
		if own == nil || entry.Edit == nil || cmd.Workspace != "" && entry.Edit.Workspace != cmd.Workspace || own.st.attempted || entry.Phase != ledger.Pending || entry.Process != nil || entry.Edit.Path != mutation.ScratchPath(cmd.OperationID) {
			return
		}
		owner := ownerOf(h, cmd.OperationID)
		if s.run.Owner() != owner || owner != nil && (s.run.operation != cmd.OperationID || s.run.workspace != entry.Edit.Workspace || s.run.ctx.Err() != nil) {
			return
		}
		if !priorsEligible(h, cmd.OperationID) {
			return
		}
		own.st.attempted = true
		s.stagePending = true
		done := make(chan struct{})
		s.stageDone = done
		bounded, cancel := context.WithCancel(ctx)
		stop := v.after(s.lifetime, cancel)
		held = &Stage{l: &lease{gate: gate, v: v, owner: s.owner, ctx: bounded, cancel: cancel, stop: stop, gateDone: done}}
	})
	if held == nil {
		return nil, ErrUnavailable
	}
	return &BeginStageResult{Stage: held}, nil
}

// Run lends the stage owner's descriptor to use. It may be entered once, and
// cannot race a release or be reentered.
func (st *Stage) Run(use func(context.Context, int, port.Root) error) error {
	if st == nil || st.l == nil || use == nil {
		return ErrUnavailable
	}
	l := st.l
	l.gate.Lock()
	if l.releasing || l.runDone != nil {
		l.gate.Unlock()
		return ErrUnavailable
	}
	done := make(chan struct{})
	l.runDone = done
	l.gate.Unlock()
	defer close(done)
	return l.owner.Run(l.ctx, use)
}

// Cancel cancels the attempt's context; it never releases the gate.
func (st *Stage) Cancel() {
	if st != nil && st.l != nil {
		st.l.cancel()
	}
}

// Release is idempotent and joins a running native attempt. The owner calls
// it only after terminal Save; it never executes native work or journal
// writes. Its own Gate is released before it takes L.
func (st *Stage) Release() {
	if st == nil || st.l == nil {
		return
	}
	l := st.l
	l.gate.Lock()
	if l.releaseDone != nil {
		done := l.releaseDone
		l.gate.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	l.releaseDone, l.releasing = done, true
	runDone := l.runDone
	l.gate.Unlock()
	if runDone != nil {
		<-runDone
	}
	l.stop()
	l.cancel()
	l.v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		l.v.s.stagePending = false
		l.v.s.stageDone = nil
		close(l.gateDone)
	})
	close(done)
}

// WaitStageCommand joins the held stage and every pending attempt.
type WaitStageCommand struct{}

// WaitStageResult is empty: everything joined has ended.
type WaitStageResult struct{}

// WaitStage joins terminal persistence after the native owner has returned:
// the held stage, the preflight, the run's current call and every pending
// scratch attempt. It never holds L while it waits.
func (v *Service) WaitStage(_ context.Context, _ WaitStageCommand) (*WaitStageResult, error) {
	s := v.s
	var done <-chan struct{}
	var attempts []<-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if s.stageDone != nil {
			done = s.stageDone
		}
		if s.preflight != nil {
			attempts = append(attempts, s.preflight)
		}
		if s.run != nil && s.run.active && s.run.callDone != nil {
			attempts = append(attempts, s.run.callDone)
		}
		h.Attempts()(func(id string, a *Attempt) bool {
			if h.Entry(id).Phase == ledger.Pending && a.st.done != nil {
				attempts = append(attempts, a.st.done)
			}
			return true
		})
	})
	if done != nil {
		<-done
	}
	for _, attemptDone := range attempts {
		<-attemptDone
	}
	return &WaitStageResult{}, nil
}

// CloseStageAdmissionCommand closes stage admission for good.
type CloseStageAdmissionCommand struct{}

// CloseStageAdmissionResult is empty: admission is closed.
type CloseStageAdmissionResult struct{}

// CloseStageAdmission must precede the stage owner's join. Under the same L
// it makes a later BeginStage impossible before WaitStage reads the held
// stage, and it cancels the current run.
func (v *Service) CloseStageAdmission(_ context.Context, _ CloseStageAdmissionCommand) (*CloseStageAdmissionResult, error) {
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		v.s.stageClosed = true
		if v.s.run != nil {
			v.s.run.cancel()
		}
	})
	return &CloseStageAdmissionResult{}, nil
}

// StopAdmissionCommand stops admission of staged and parent work for good.
type StopAdmissionCommand struct{}

// StopAdmissionResult is empty: both admissions are closed.
type StopAdmissionResult struct{}

// StopAdmission is what must happen before the stage owner is closed: stage
// admission closes and the run is cancelled, then the parent is signalled.
// Neither step can fail.
func (v *Service) StopAdmission(ctx context.Context, _ StopAdmissionCommand) (*StopAdmissionResult, error) {
	_, _ = v.CloseStageAdmission(ctx, CloseStageAdmissionCommand{})
	_, _ = v.StopParent(ctx, StopParentCommand{})
	return &StopAdmissionResult{}, nil
}
