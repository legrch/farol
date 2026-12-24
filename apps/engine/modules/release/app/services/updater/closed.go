package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"time"
)

// closedDependencies are the closed updater's private deterministic seams. The
// only production caller supplies the Service's fixed ports. No caller can
// supply an allowed bool or authenticator.
type closedDependencies struct {
	take      func() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error)
	borrow    func(client.UpdaterLease, func() error) error
	open      func(context.Context, release.HelperRequest, time.Time) (client.UpdaterRoutes, error)
	admission func(client.UpdaterFiles, client.UpdaterLease, release.HelperRequest, []byte, time.Time) (client.UpdaterAdmission, error)
	// ready completes pre-ACK application readiness inside the borrowed routes.
	// The updater wraps ONLY the preflight scope (observation-only); it ends
	// before the ready frame and is never the post-continuation callback scope.
	ready func(context.Context, capability.UpdaterMilestone, helper) (capability.UpdaterReadiness, error)
	// execute composes the single post-continuation Milestone.Execute under the
	// callback scope's own custody. Only helper.execute reaches it.
	execute executor
	shared
}

// shared are the protocol, Milestone, clock and gate owners of both updaters.
type shared struct {
	bind      func(context.Context, []byte) (capability.UpdaterProtocol, error)
	milestone func(context.Context, release.HelperRequest, ...capability.HelperRecoveryPolicies) (capability.UpdaterMilestone, error)
	clock     client.UpdaterClock
	gates     capability.UpdaterGates
}

func (d shared) bound(ctx context.Context, until time.Time) error { return bound(d.clock, ctx, until) }

func (d shared) state(s state) *state { return newState(d.gates, d.clock, s) }

// closedValid is the closed subset. It requires a physical slot proof,
// including explicit legacy location; the old optional-location branch is
// deliberately unsupported. Relaunch is deliberately unselected: its gate is
// CLOSED. Everything else is refused before any IO or frame, so no later step
// can reach a launch effect.
func closedValid(r release.HelperRequest) bool {
	return r.Predecessor != nil && r.LeaseIdentity != nil && r.InstallLocation != nil && r.Predecessor.Kind == "confirmed_closed" && (r.Action == "apply" || r.Action == "rollback") && !r.Relaunch
}

// withClosed composes closed custody, pre-ACK application readiness and
// protocol. It executes no journal, installation, recovery or relaunch
// operation itself: readiness is observation-only and its result is merely
// retained for the callback's execution step. The ready frame is emitted only
// after custody AND readiness; it is not terminal evidence. The caller supplies
// its original absolute bound, captured before request work; request
// WaitSeconds and later contexts never start a fresh budget.
func withClosed(ctx context.Context, until time.Time, fn func(helper) error, deps closedDependencies) (result error) {
	// Capture before constructors, request IO, route opening or protocol work.
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(until) {
			until = d
		}
	}
	input, channels, lease, takeErr := deps.take()
	exposed := false
	var scoped *state
	defer func() {
		if p := recover(); p != nil {
			result = join(true, result, panicOf(p))
		}
		if channels != nil {
			result = join(exposed, result, channels.Close())
		}
		if input != nil {
			result = join(exposed, result, input.Close())
		}
		result = join(exposed, result, deps.bound(ctx, until))
		if scoped != nil && result != nil {
			scoped.retainUnknown(result)
		}
	}()
	if takeErr != nil {
		return fail(false, takeErr)
	}
	if fn == nil || input == nil || channels == nil {
		return fail(false)
	}
	if err := deps.bound(ctx, until); err != nil {
		return err
	}
	effective, cancel := deps.clock.Effective(ctx, ctx, until)
	defer cancel()
	data, err := input.Read(effective, until)
	if err != nil {
		return fail(false, err)
	}
	protocol, err := deps.bind(effective, data)
	if err != nil {
		return fail(false, err)
	}
	request, err := protocol.Request(effective)
	if err != nil {
		return fail(false, err)
	}
	if !closedValid(request) {
		return fail(false)
	}
	if err := deps.bound(effective, until); err != nil {
		return err
	}
	// From here the request is known: a provably clean pre-ACK refusal is sent
	// as the one refused frame (see refusalPath) instead of staying silent.
	refusal := &refusalPath{ctx: effective, until: until, clock: deps.clock, protocol: protocol, operationID: request.OperationID, emit: channels.Emit, exposed: &exposed}
	milestone, err := deps.milestone(effective, request)
	if err != nil {
		return refusal.refuse(err)
	}
	if milestone == nil {
		return fail(false)
	}
	expected, err := protocol.BuildSlotBinding(effective)
	if err != nil {
		return refusal.refuse(err)
	}
	if len(expected) == 0 {
		return fail(false)
	}
	return refusal.finish(deps.borrow(lease, func() (err error) {
		routes, err := deps.open(effective, request, until)
		if err != nil {
			return refusal.refuse(err)
		}
		if routes == nil {
			return fail(true)
		}
		routesClosed := false
		closeRoutes := func() error {
			if routesClosed {
				return nil
			}
			routesClosed = true
			return routes.Close()
		}
		defer func() { err = join(exposed, err, closeRoutes()) }()
		return refusal.beforeCallback(routes.WithFiles(effective, refusal.settle(func(borrow client.UpdaterFiles) (err error) {
			admission, err := deps.admission(borrow, lease, request, expected, until)
			if err != nil {
				return refusal.refuse(err)
			}
			if admission == nil {
				return fail(true)
			}
			defer func() { err = join(exposed, err, admission.Close()) }()
			check := func() error {
				checked, bounded := admission.Check(effective), deps.bound(effective, until)
				if checked != nil && bounded == nil && !exposed {
					return refusal.refuse(checked)
				}
				return join(exposed, checked, bounded)
			}
			if err = check(); err != nil {
				return err
			}
			// Application readiness follows the first custody proof and precedes
			// the frame. A provably clean refusal here sends the one refused
			// frame; any other failure exposes nothing and is unknown.
			preflight := deps.state(state{files: borrow, request: requestCopy(request), original: effective, until: until, admission: admission})
			var readiness capability.UpdaterReadiness
			err = call(func() (e error) {
				if deps.ready == nil {
					return fail(true)
				}
				readiness, e = deps.ready(effective, milestone, helper{preflight})
				return e
			})
			// Join every entered preflight call before judging the result.
			preflight.end()
			// Uncertainty retained before this judgement is sticky: it forbids a
			// refusal even when the final error is itself a clean classification.
			prior := preflight.unknown()
			if err != nil {
				preflight.retainUnknown(err)
				if prior == nil {
					return refusal.refuse(err)
				}
				return fail(false, err)
			}
			if err = preflight.unknown(); err != nil {
				return fail(false, err)
			}
			if readiness == nil {
				// A seam that reports success without a result is an internal
				// defect, retained as unknown exactly like an error or panic.
				err = fail(true)
				preflight.retainUnknown(err)
				return err
			}
			frame, err := protocol.BuildHandoff(effective, updaterdomain.ClosedPredecessorReady, nil)
			if err != nil {
				return fail(false, err)
			}
			// Fence after readiness, immediately before the only ACK attempt.
			if err = check(); err != nil {
				return err
			}
			// There is one actual attempt: from here a failure is unknown and no
			// refused frame follows the ready frame. Before this point a clean
			// refusal sent the one refused frame instead (refusal.refuse);
			// neither path retries or receipts.
			exposed = true
			if err = channels.Emit(effective, until, frame); err != nil {
				return fail(true, err)
			}
			if err = check(); err != nil {
				return err
			}
			continuation, err := channels.AwaitContinue(effective, until)
			if err != nil {
				return fail(true, err)
			}
			if err = protocol.ValidateContinuation(effective, continuation); err != nil {
				return fail(true, err)
			}
			if err = check(); err != nil {
				return err
			}
			// Preserve CLOSED sequencing: update_lock happens AFTER continuation
			// and closed/inherited recheck, never while waiting for the parent's
			// release.
			if err = admission.AcquireUpdate(effective); err != nil {
				return fail(true, err)
			}
			if err = check(); err != nil {
				return err
			}
			callback := deps.state(state{files: borrow, request: requestCopy(request), original: effective, until: until, admission: admission, milestone: milestone, readiness: readiness, execution: deps.execute, updateHeld: true})
			scoped = callback
			return settleCallback(callback, fn, check)
		})), closeRoutes)
	}))
}

// settleCallback runs the one callback scope. It joins every already-entered
// scoped call before cleanup, even after cancellation or a callback panic, and
// no descriptor closure detaches.
func settleCallback(callback *state, fn func(helper) error, check func() error) (err error) {
	defer func() {
		callback.end()
		err = join(true, err, callback.unknown())
	}()
	err = call(func() error { return fn(helper{callback}) })
	if err != nil {
		callback.retainUnknown(err)
	}
	callback.end()
	if err != nil {
		return fail(true, err)
	}
	if err = callback.unknown(); err != nil {
		return err
	}
	if err = check(); err != nil {
		callback.retainUnknown(err)
		return err
	}
	return nil
}
