// Package probe observes one bound process through the legacy ps token.
// It grants no execution or termination authority over that process.
package probe

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"math"
	"time"
)

const (
	observationCap = 3 * time.Second
	cleanupCap     = time.Second
	streamLimit    = 4096
)

// Probe binds an immutable PID. A failed observation is sticky: its unknown
// result cannot authorize another native attempt on the same Probe.
type Probe struct{ *probeState }

// Copying the public wrapper cannot split the taint or lifecycle owner.
type probeState struct {
	pid       int
	boundary  boundary
	gate      chan struct{}
	tainted   bool
	taintKind release.ProcessProbeFailureKind
	retained  *observation // accessed only while holding gate; late owner retains itself
}

var _ client.ProcessProbe = (*Probe)(nil)

// New has no target-process effects. Production observation is Darwin-only;
// portable fixtures do not qualify native token or updater behavior.
func New(pid int) (*Probe, error) {
	if !validPID(pid) {
		return nil, failure(release.ProcessProbeInput)
	}
	if !supported() {
		return nil, failure(release.ProcessProbeUnknown)
	}
	return newProbe(pid, nativeBoundary{}), nil
}

func validPID(pid int) bool { return pid >= 2 && int64(pid) <= math.MaxInt32 }

func newProbe(pid int, b boundary) *Probe {
	p := &Probe{&probeState{pid: pid, boundary: b, gate: make(chan struct{}, 1)}}
	p.gate <- struct{}{}
	return p
}

// PID is correlation only; it performs no native lookup.
func (p *Probe) PID() int {
	if p == nil || p.probeState == nil {
		return 0
	}
	return p.pid
}

// Absent reports that signal 0 answered "no such process" just now. It is a
// primitive of its own, so a probe whose ps observation failed still answers it.
// False proves nothing.
func (p *Probe) Absent() bool {
	return p != nil && p.probeState != nil && p.boundary != nil && validPID(p.pid) && p.boundary.absent(p.pid)
}

// Join retains custody until the ORIGINAL observation, native Wait, stop (if
// already requested) and output producers actually return. It starts no probe,
// kill or replacement cleanup. There is deliberately no renewed deadline: the
// bounded Observe result stays failed/unknown even if cleanup later completes.
// A helper must call Join before releasing borrowed routes/lease or exiting.
func (p *Probe) Join() error {
	if p == nil || p.probeState == nil || p.gate == nil {
		return failure(release.ProcessProbeInput)
	}
	<-p.gate
	defer func() { p.gate <- struct{}{} }()
	if p.retained != nil {
		<-p.retained.done
		if !p.retained.cleanupKnown() {
			return failure(release.ProcessProbeCleanupUnknown)
		}
	}
	if p.tainted {
		return failure(p.taintKind)
	}
	return nil
}

// Observe preserves until's original absolute deadline, including its monotonic
// component. Serialization, native observation and result publication share one
// budget. Cleanup has a separate fixed cap and cannot authorize a late result.
func (p *Probe) Observe(ctx context.Context, until time.Time) (client.ProcessObservation, error) {
	if p == nil || p.probeState == nil || !validPID(p.pid) || p.gate == nil || p.boundary == nil || ctx == nil || until.IsZero() {
		return unknown(), failure(release.ProcessProbeInput)
	}
	deadline := time.Now().Add(observationCap)
	if until.Before(deadline) {
		deadline = until
	}
	if contextUntil, ok := ctx.Deadline(); ok && contextUntil.Before(deadline) {
		deadline = contextUntil
	}
	if err := budgetFailure(ctx, deadline); err != nil {
		return unknown(), err
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return unknown(), budgetFailure(ctx, deadline)
	case <-timer.C:
		return unknown(), failure(release.ProcessProbeDeadline)
	case <-p.gate:
	}
	defer func() { p.gate <- struct{}{} }()
	if err := budgetFailure(ctx, deadline); err != nil {
		return unknown(), err
	}
	if p.tainted {
		return unknown(), failure(p.taintKind)
	}
	o := newObservation(ctx, deadline, p.pid, p.boundary)
	p.retained = o
	go o.run()
	var frozen release.ProcessProbeFailureKind
	select {
	case <-o.done:
		if err := budgetFailure(ctx, deadline); err != nil {
			frozen = failureKind(err)
			break
		}
		result, err := o.result()
		if late := budgetFailure(ctx, deadline); late != nil {
			frozen = failureKind(late)
			break
		}
		if err != nil {
			p.tainted, p.taintKind = true, failureKind(err)
		}
		if o.cleanupKnown() {
			p.retained = nil
		}
		return result, err
	case <-ctx.Done():
		frozen = release.ProcessProbeCanceled
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			frozen = release.ProcessProbeDeadline
		}
	case <-timer.C:
		frozen = release.ProcessProbeDeadline
	case <-o.overflow:
		frozen = release.ProcessProbeUnknown
	}
	// Nothing after this point can publish a successful or absent observation.
	p.tainted = true
	o.stop()
	cleanup := time.NewTimer(cleanupCap)
	defer cleanup.Stop()
	select {
	case <-o.done:
		if !o.cleanupKnown() {
			frozen = release.ProcessProbeCleanupUnknown
		} else {
			p.retained = nil
		}
	case <-cleanup.C:
		// The same owner keeps its original child and pending native operations.
		// No second attempt or replacement cleanup owner is created.
		frozen = release.ProcessProbeCleanupUnknown
	}
	p.taintKind = frozen
	return unknown(), failure(frozen)
}

func unknown() client.ProcessObservation {
	return client.ProcessObservation{Presence: client.ProcessUnknown}
}
func failure(kind release.ProcessProbeFailureKind) error {
	return &release.ProcessProbeFailure{Kind: kind}
}

func failureKind(err error) release.ProcessProbeFailureKind {
	var f *release.ProcessProbeFailure
	if errors.As(err, &f) {
		return f.Kind
	}
	return release.ProcessProbeCleanupUnknown
}

func budgetFailure(ctx context.Context, deadline time.Time) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return failure(release.ProcessProbeDeadline)
		}
		return failure(release.ProcessProbeCanceled)
	}
	if !time.Now().Before(deadline) {
		return failure(release.ProcessProbeDeadline)
	}
	return nil
}
