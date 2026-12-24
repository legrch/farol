package updater

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/release/app/ports/capability"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
)

// helper is one scope handle. Copies share one scope, one nested borrow
// attempt and sticky unknown state. The only files exposure is a synchronous
// callback. Retaining a handle cannot renew its scope.
type helper struct{ state *state }

type state struct {
	// mu guards the fields below; native serializes custody rechecks.
	mu, native   release.StateGate
	active, used bool
	// calls counts entered scoped calls; idle closes when the last one of an
	// ended scope returns.
	calls     int
	idle      chan struct{}
	clock     client.UpdaterClock
	files     client.UpdaterFiles
	request   release.HelperRequest
	original  context.Context
	until     time.Time
	admission client.UpdaterAdmission
	retained  error
	// Retained for the single execution step. Only helper.execute consumes
	// them, once. relaunch is set by the live updater alone.
	milestone capability.UpdaterMilestone
	readiness capability.UpdaterReadiness
	execution executor
	relaunch  *relaunch
	// updateHeld is set only at construction of the post-AcquireUpdate
	// callback scope, after AcquireUpdate returned success and the next custody
	// check passed. The preflight scope never sets it. The admission's Check
	// verifies the update lease only when one exists, so it cannot prove this.
	updateHeld bool
	// effect records that the execution asked for an exchange of slots or for
	// a launch: nothing may then be opened again, unless the first exchange was
	// certainly refused.
	effect bool
}

// recordEffect reports whether this call is the one that set the record.
func (s *state) recordEffect() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.effect
	s.effect = true
	return first
}

// withdrawEffect is for the caller that set the record and learned that
// certainly nothing happened.
func (s *state) withdrawEffect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.effect = false
}

func (s *state) effectRecorded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.effect
}

// newState activates s with its own fresh gates and clock.
func newState(gates capability.UpdaterGates, clock client.UpdaterClock, s state) *state {
	s.mu, s.native, s.clock, s.active = gates.Gate(), gates.Gate(), clock, true
	return &s
}

func (s *state) begin(consume bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.retained != nil || consume && s.used {
		return fail(s.retained != nil, s.retained)
	}
	if consume {
		s.used = true
	}
	s.calls++
	return nil
}

func (s *state) done() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls--
	if s.calls == 0 && s.idle != nil {
		close(s.idle)
		s.idle = nil
	}
}

func (s *state) retainUnknown(e error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e == nil {
		e = fail(true)
	}
	s.retained = join(true, s.retained, e)
}

func (s *state) unknown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retained
}

// end closes the scope and joins every already-entered scoped call.
func (s *state) end() {
	s.mu.Lock()
	s.active = false
	idle := s.idle
	if idle == nil && s.calls > 0 {
		idle = make(chan struct{})
		s.idle = idle
	}
	s.mu.Unlock()
	if idle != nil {
		<-idle
	}
}

func (h helper) unknown() error {
	if h.state == nil {
		return fail(true)
	}
	return h.state.unknown()
}

func (h helper) retainUnknown(e error) {
	if h.state != nil {
		h.state.retainUnknown(e)
	}
}

func bound(clock client.UpdaterClock, ctx context.Context, until time.Time) error {
	if ctx == nil || until.IsZero() {
		return fail(false)
	}
	deadline, bounded := ctx.Deadline()
	var late error
	if updaterdomain.Late(until, deadline, bounded, clock.Now) {
		late = context.DeadlineExceeded
	}
	return join(false, ctx.Err(), context.Cause(ctx), late)
}

// reverify matches the COMPLETE original request, then observes the same
// actual native owners. It is suitable for the existing runtime's Reverify
// port, not a caller assertion. Any failed fence permanently closes this
// owner's authority.
func (h helper) reverify(ctx context.Context, r release.HelperRequest) (err error) {
	if h.state == nil {
		return fail(false)
	}
	o := h.state
	if err = o.begin(false); err != nil {
		return err
	}
	defer o.done()
	o.native.Lock()
	defer o.native.Unlock()
	defer func() {
		if err != nil {
			o.retainUnknown(err)
		}
	}()
	if err = o.unknown(); err != nil {
		return err
	}
	if ctx == nil || !sameRequest(r, o.request) {
		return fail(false)
	}
	effective, cancel := o.clock.Effective(ctx, o.original, o.until)
	defer cancel()
	if err = bound(o.clock, effective, o.until); err != nil {
		return err
	}
	return join(false, o.admission.Check(effective), bound(o.clock, effective, o.until))
}

func (h helper) withFiles(ctx context.Context, fn func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error) (err error) {
	if h.state == nil {
		return fail(false)
	}
	o := h.state
	if err = o.begin(true); err != nil {
		return err
	}
	defer o.done()
	defer func() {
		if err != nil {
			o.retainUnknown(err)
		}
	}()
	if fn == nil || ctx == nil {
		return fail(false)
	}
	if err = h.reverify(ctx, o.request); err != nil {
		return err
	}
	effective, cancel := o.clock.Effective(ctx, o.original, o.until)
	defer cancel()
	err = call(func() error { return fn(effective, o.files, requestCopy(o.request), o.until) })
	if err != nil {
		return fail(true, err)
	}
	return h.reverify(ctx, o.request)
}

func requestCopy(r release.HelperRequest) release.HelperRequest {
	if r.RelaunchPresentation != nil {
		v := *r.RelaunchPresentation
		r.RelaunchPresentation = &v
	}
	if r.InstallLocation != nil {
		v := *r.InstallLocation
		r.InstallLocation = &v
	}
	if r.Predecessor != nil {
		v := *r.Predecessor
		r.Predecessor = &v
	}
	if r.LeaseIdentity != nil {
		v := *r.LeaseIdentity
		r.LeaseIdentity = &v
	}
	return r
}

// sameRequest compares every field of two requests, including the values
// behind each optional pointer.
func sameRequest(a, b release.HelperRequest) bool {
	if (a.RelaunchPresentation == nil) != (b.RelaunchPresentation == nil) || a.RelaunchPresentation != nil && *a.RelaunchPresentation != *b.RelaunchPresentation {
		return false
	}
	if (a.InstallLocation == nil) != (b.InstallLocation == nil) || a.InstallLocation != nil && *a.InstallLocation != *b.InstallLocation {
		return false
	}
	if (a.Predecessor == nil) != (b.Predecessor == nil) || a.Predecessor != nil && *a.Predecessor != *b.Predecessor {
		return false
	}
	if (a.LeaseIdentity == nil) != (b.LeaseIdentity == nil) || a.LeaseIdentity != nil && *a.LeaseIdentity != *b.LeaseIdentity {
		return false
	}
	a.RelaunchPresentation, b.RelaunchPresentation = nil, nil
	a.InstallLocation, b.InstallLocation = nil, nil
	a.Predecessor, b.Predecessor = nil, nil
	a.LeaseIdentity, b.LeaseIdentity = nil, nil
	return a == b
}

// logTo writes a best-effort diagnostic record when a route set is borrowed.
func logTo(files client.UpdaterFiles, phase, code string) {
	if files != nil {
		files.Log(phase, code)
	}
}
