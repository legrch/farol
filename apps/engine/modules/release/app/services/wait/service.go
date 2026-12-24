// Package wait observes one predecessor identity and waits for its exit.
// It grants no readiness, process control, admission or application effect authority.
package wait

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// Failure exposes a closed code and preserves observation uncertainty. Neither
// value authorizes retry or settles an application effect.
type Failure struct {
	Code      string
	Uncertain bool
}

func (f *Failure) Error() string { return f.Code }

// UpdaterUnknown classifies the failure for the release updater: nil and
// uncertain observations are unknown (updaterdomain.Classified).
func (f *Failure) UpdaterUnknown() bool { return f == nil || f.Uncertain }

// UpdaterRefusal is a certain observation refusal (updaterdomain.ClassifiedRefusal).
func (f *Failure) UpdaterRefusal() (phase, code string, ok bool) {
	if f == nil || f.Uncertain {
		return "", "", false
	}
	return "refused", f.Code, true
}

// Service retains a private confirmation witness for its immutable probe/token.
// Copies share consumption state and cannot mint another confirmation or wait.
type Service struct{ session *session }

type session struct {
	expected string
	probe    client.ProcessProbe
	clock    client.ProcessWaitClock
	gate     chan struct{}
	confirm  bool
	witness  bool
	wait     bool
}

// New requires trusted, non-panicking ports without typed-nil implementations.
// Trusted native composition owns concrete dependency validation. Construction
// performs no calls into either port.
func New(expected string, probe client.ProcessProbe, clock client.ProcessWaitClock) (*Service, error) {
	if !token(expected) {
		return nil, failure("process_input", false)
	}
	if probe == nil || clock == nil {
		return nil, failure("process_dependency", false)
	}
	return &Service{session: &session{expected: expected, probe: probe, clock: clock, gate: make(chan struct{}, 1)}}, nil
}

// Capture accepts only a valid positively observed identity, preserving its exact
// already-trimmed bytes. All time comes from clock; until is never renewed.
// Its ports have the same trusted non-panicking, non-typed-nil precondition as New.
func Capture(ctx context.Context, until time.Time, probe client.ProcessProbe, clock client.ProcessWaitClock) (string, error) {
	if probe == nil || clock == nil {
		return "", failure("process_dependency", false)
	}
	op, err := operationFor(ctx, until, clock)
	if err != nil {
		return "", err
	}
	observation, err := op.observe(probe, false)
	if err != nil {
		return "", err
	}
	if observation.Presence != client.ProcessPresent {
		return "", failure("process_unknown", false)
	}
	if err := op.check(false); err != nil {
		return "", err
	}
	return observation.Start, nil
}

// ConfirmIdentityCommand carries the original absolute bound.
type ConfirmIdentityCommand struct{ Until time.Time }

type ConfirmIdentityResult struct{}

// ConfirmIdentity consumes the sole confirmation attempt, including failures.
// The caller must obtain this witness before acknowledging readiness.
func (s *Service) ConfirmIdentity(ctx context.Context, cmd ConfirmIdentityCommand) (*ConfirmIdentityResult, error) {
	if s == nil || s.session == nil {
		return nil, failure("process_dependency", false)
	}
	p := s.session
	p.gate <- struct{}{}
	if p.confirm {
		<-p.gate
		return nil, failure("process_consumed", false)
	}
	p.confirm = true
	<-p.gate
	op, err := operationFor(ctx, cmd.Until, p.clock)
	if err != nil {
		return nil, err
	}
	observation, err := op.observe(p.probe, false)
	if err != nil {
		return nil, err
	}
	if observation.Presence == client.ProcessUnknown {
		return nil, failure("process_unknown", false)
	}
	if observation.Presence != client.ProcessPresent || observation.Start != p.expected {
		return nil, failure("process_identity", false)
	}
	if err := op.check(false); err != nil {
		return nil, err
	}
	p.gate <- struct{}{}
	p.witness = true
	<-p.gate
	return &ConfirmIdentityResult{}, nil
}

// WaitExitCommand carries the original absolute bound.
type WaitExitCommand struct{ Until time.Time }

type WaitExitResult struct{}

// WaitExit consumes one wait after successful confirmation on this service.
// The trusted caller supplies the original absolute budget; helper input policy
// (including its duration bounds) belongs to the caller, not this observation port.
func (s *Service) WaitExit(ctx context.Context, cmd WaitExitCommand) (*WaitExitResult, error) {
	if s == nil || s.session == nil {
		return nil, failure("process_dependency", false)
	}
	p := s.session
	p.gate <- struct{}{}
	if !p.witness {
		<-p.gate
		return nil, failure("process_identity", false)
	}
	if p.wait {
		<-p.gate
		return nil, failure("process_consumed", false)
	}
	p.wait = true
	<-p.gate
	op, err := operationFor(ctx, cmd.Until, p.clock)
	if err != nil {
		return nil, err
	}
	running := false
	for {
		observation, err := op.observe(p.probe, running)
		if err != nil {
			return nil, err
		}
		switch observation.Presence {
		case client.ProcessAbsent:
			if err := op.check(false); err != nil {
				return nil, err
			}
			return &WaitExitResult{}, nil
		case client.ProcessPresent:
			if observation.Start != p.expected {
				return nil, failure("process_reused", false)
			}
		default:
			return nil, failure("process_unknown", false)
		}
		running = true
		remaining, err := op.remaining(true)
		if err != nil {
			return nil, err
		}
		if remaining > 100*time.Millisecond {
			remaining = 100 * time.Millisecond
		}
		err = p.clock.Sleep(ctx, remaining)
		if checkErr := op.check(err == nil); checkErr != nil {
			return nil, checkErr
		}
		if err != nil {
			return nil, observationError(err)
		}
	}
}

type operation struct {
	ctx     context.Context
	until   time.Time
	end     time.Time
	clock   client.ProcessWaitClock
	started bool
}

func operationFor(ctx context.Context, until time.Time, clock client.ProcessWaitClock) (*operation, error) {
	if ctx == nil || until.IsZero() {
		return nil, failure("process_input", false)
	}
	op := &operation{ctx: ctx, until: until, end: until, clock: clock}
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(op.end) {
		op.end = deadline
	}
	if err := op.check(false); err != nil {
		return nil, err
	}
	return op, nil
}

// running is allowed only between completed matching observations. In-flight
// expiry always remains unknown, even if the late result says absent or present.
func (op *operation) check(running bool) error {
	_, err := op.remaining(running)
	return err
}

func (op *operation) remaining(running bool) (time.Duration, error) {
	if err := op.ctx.Err(); err != nil {
		return 0, contextFailure(err, op.started)
	}
	now := op.clock.Now()
	if err := op.ctx.Err(); err != nil {
		return 0, contextFailure(err, op.started)
	}
	if !now.Before(op.end) {
		if running {
			return 0, failure("process_running", false)
		}
		return 0, failure("process_unknown", op.started)
	}
	return op.end.Sub(now), nil
}

func (op *operation) observe(probe client.ProcessProbe, running bool) (client.ProcessObservation, error) {
	if err := op.check(running); err != nil {
		return client.ProcessObservation{}, err
	}
	op.started = true
	observation, err := probe.Observe(op.ctx, op.until)
	if checkErr := op.check(false); checkErr != nil {
		return client.ProcessObservation{}, checkErr
	}
	if err != nil {
		return client.ProcessObservation{}, observationError(err)
	}
	if !validObservation(observation) {
		return client.ProcessObservation{}, failure("process_unknown", false)
	}
	return observation, nil
}

// observationError reads the whole cause graph. A cancellation in any branch
// keeps its own code. The failure is certain only when every branch ends in a
// probe failure that is certain; a cause that reports an unknown outcome, a
// missing or foreign cause, or a graph too large to read, is not.
func observationError(err error) error {
	canceled, certain := false, true
	complete := updaterdomain.Walk(err, func(e error) bool {
		probe, _ := e.(*release.ProcessProbeFailure)
		if matches(e, context.Canceled) || probe != nil && probe.Kind == release.ProcessProbeCanceled {
			canceled = true
			return false
		}
		unknown, answered := updaterdomain.Verdict(e)
		certain = certain && !unknown
		switch e.(type) {
		case interface{ Unwrap() []error }, interface{ Unwrap() error }:
		default:
			// A leaf: only a probe failure can end a certain branch.
			certain = certain && answered && probe != nil
		}
		return true
	})
	if canceled {
		return failure("context_cancelled", true)
	}
	return failure("process_unknown", !complete || !certain)
}

// matches is errors.Is for one node of a walk; errors.Is itself never returns
// from a cyclic graph.
func matches(err, target error) bool {
	if err == target {
		return true
	}
	m, ok := err.(interface{ Is(error) bool })
	return ok && m.Is(target)
}

func contextFailure(err error, started bool) error {
	if errors.Is(err, context.Canceled) {
		return failure("context_cancelled", started)
	}
	return failure("process_unknown", started)
}

func validObservation(o client.ProcessObservation) bool {
	switch o.Presence {
	case client.ProcessAbsent, client.ProcessUnknown:
		return o.Start == ""
	case client.ProcessPresent:
		return token(o.Start)
	default:
		return false
	}
}

func token(value string) bool {
	if len(value) < 1 || len(value) > 128 || !utf8.ValidString(value) || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

func failure(code string, uncertain bool) error {
	return &Failure{Code: code, Uncertain: uncertain}
}

// Waits is the live release updater's process-wait owner (capability.UpdaterWaits).
type Waits struct{}

var _ capability.UpdaterWaits = Waits{}

// New binds a waiter; a typed-nil service is never returned as a waiter.
func (Waits) New(expected string, probe client.ProcessProbe, clock client.ProcessWaitClock) (capability.ProcessWaiter, error) {
	s, err := New(expected, probe, clock)
	if s == nil {
		return nil, err
	}
	return waiter{service: s}, err
}

// AwaitAbsenceCommand carries the original absolute bound.
type AwaitAbsenceCommand struct{ Until time.Time }

type AwaitAbsenceResult struct{}

// AwaitAbsence asks the confirmed process's probe for the kernel's absence
// answer until the bound. It consumes nothing and reads no ps output.
func (s *Service) AwaitAbsence(ctx context.Context, cmd AwaitAbsenceCommand) (*AwaitAbsenceResult, error) {
	if s == nil || s.session == nil || ctx == nil {
		return nil, failure("process_dependency", false)
	}
	p := s.session
	p.gate <- struct{}{}
	witness := p.witness
	<-p.gate
	if !witness {
		return nil, failure("process_identity", false)
	}
	for !p.probe.Absent() {
		remaining := cmd.Until.Sub(p.clock.Now())
		if ctx.Err() != nil || remaining <= 0 {
			return nil, failure("process_running", false)
		}
		if err := p.clock.Sleep(ctx, min(remaining, 100*time.Millisecond)); err != nil {
			return nil, observationError(err)
		}
	}
	return &AwaitAbsenceResult{}, nil
}

// waiter is capability.ProcessWaiter over one original service.
type waiter struct{ service *Service }

func (w waiter) ConfirmIdentity(ctx context.Context, until time.Time) error {
	_, err := w.service.ConfirmIdentity(ctx, ConfirmIdentityCommand{Until: until})
	return err
}

func (w waiter) WaitExit(ctx context.Context, until time.Time) error {
	_, err := w.service.WaitExit(ctx, WaitExitCommand{Until: until})
	return err
}

func (w waiter) AwaitAbsence(ctx context.Context, until time.Time) error {
	_, err := w.service.AwaitAbsence(ctx, AwaitAbsenceCommand{Until: until})
	return err
}

// Measure is the updater's observation of this very process (the relaunch
// hint's pid and process start). It captures the start once and joins the
// probe before returning, on every path. A clean, certain capture refusal is a
// launch_helper_identity refusal; a join failure or anything else stays an
// opaque failure the runtime classifies as uncertain.
func (Waits) Measure(ctx context.Context, until time.Time, pid int, probe client.UpdaterProbe, clock client.ProcessWaitClock) (release.HelperSelfIdentity, error) {
	start, captureErr := Capture(ctx, until, probe, clock)
	joinErr := probe.Join()
	if joinErr != nil || captureErr != nil {
		if f, ok := captureErr.(*Failure); ok && f != nil && !f.Uncertain && joinErr == nil {
			return release.HelperSelfIdentity{}, &release.HelperRecoveryFailure{Code: "launch_helper_identity", Phase: "refused", Cause: captureErr}
		}
		return release.HelperSelfIdentity{}, join(true, captureErr, joinErr)
	}
	return release.HelperSelfIdentity{PID: int64(pid), ProcessStart: start}, nil
}
