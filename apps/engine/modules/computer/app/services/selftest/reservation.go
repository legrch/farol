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
