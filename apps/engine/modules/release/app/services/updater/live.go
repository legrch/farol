package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"time"
)

// The live updater composes the LIVE-predecessor apply and rollback path of
// resources/native/update_helper.py (run(), the non-closed branches) over the
// existing Go owners. The desktop selects it (`run-live-release-helper`)
// whenever no promotion lease is transferred. It accepts apply and rollback,
// each with or without relaunch, and recover with relaunch only (offline
// recover refuses before any IO). Requested relaunch follows verified target
// installation or restoration of the source as rolled_back (Milestone.Execute).
// Cancelled recovery stays closed. Recover alone attaches the recovery policy
// owner to its Milestone. The closed composition still refuses relaunch and
// recover; the scope state, readiness, execution and terminal classification
// are the same owners it uses.
//
// Order, mirroring Python (apply 1258-1265, rollback 1331-1348):
//
//	parse -> validate -> routes -> custody check -> update lock -> original
//	running marker -> pre-ACK readiness -> predecessor identity -> waiting_for_exit
//	-> wait for that exact process to exit -> promotion lease + diagnostic Quit observation ->
//	custody check -> callback scope (Execute once).
//
// After the ACK the desktop quits. An attempt that ends with no launch asked for
// reopens the build it knows the slot holds, once (relaunch.go).
//
// There is no continuation channel and no inherited lease: fd3 is the request
// and fd4 the ACK, exactly the live launch layout of installed-update-helper.ts.

type liveDependencies struct {
	take      func() (client.UpdaterInput, client.UpdaterAck, error)
	open      func(context.Context, release.HelperRequest, time.Time) (client.UpdaterRoutes, error)
	admission func(client.UpdaterFiles, release.HelperRequest, []byte, time.Time) (client.UpdaterLiveAdmission, error)
	ready     func(context.Context, capability.UpdaterMilestone, helper) (capability.UpdaterReadiness, error)
	execute   executor
	// measure observes this very process for the relaunch hint (Python
	// process_start of os.getpid()). It is consulted only through a request
	// that asked for relaunch.
	measure func(context.Context, time.Time) (release.HelperSelfIdentity, error)
	// reopen launches the build an attempt left installed without a launch.
	reopen func(context.Context, client.UpdaterConfig, release.HelperBuild) error
	// now supplies the wait budget's start.
	now func() time.Time
	// recovery is the policy owner attached to the Milestone of a recover
	// request ONLY (apply and rollback never carry it).
	recovery capability.HelperRecoveryPolicies
	shared
}

// liveMilestone constructs the request's Milestone. The recovery policy owner
// is attached for a recover request alone: apply and rollback keep the
// policy-free Milestone, exactly as the closed updater does.
func liveMilestone(ctx context.Context, request release.HelperRequest, deps liveDependencies) (capability.UpdaterMilestone, error) {
	if request.Action == "recover" {
		return deps.milestone(ctx, request, deps.recovery)
	}
	return deps.milestone(ctx, request)
}

// liveValid is the accepted subset: a live predecessor (no closed proof, no
// inherited lease), an explicit physical install location, and apply or
// rollback with relaunch either way, or recover WITH relaunch (the desktop's
// Recover button; offline recover has no production caller and stays refused).
// Everything else is refused before any IO or frame.
func liveValid(r release.HelperRequest) bool {
	return r.Predecessor == nil && r.LeaseIdentity == nil && r.InstallLocation != nil &&
		(r.Action == "apply" || r.Action == "rollback" || r.Action == "recover" && r.Relaunch)
}

func withLive(ctx context.Context, until time.Time, fn func(helper) error, deps liveDependencies) (result error) {
	// Capture before constructors, request IO, route opening or protocol work.
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(until) {
			until = d
		}
	}
	input, channels, takeErr := deps.take()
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
	if fn == nil || input == nil || channels == nil || deps.now == nil {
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
	// Offline recover and every other unsupported shape are refused here,
	// before any IO or frame, so no later step can reach a recovery effect.
	if !liveValid(request) {
		return fail(false)
	}
	// Relaunch capabilities exist only for a request that asked for them. The
	// hint is built by the protocol owner bound to THIS request ("completed" is
	// the phase the relaunched desktop expects), never from request-supplied
	// text.
	var launch *relaunch
	if request.Relaunch {
		launch = &relaunch{
			arguments: func(c context.Context, self release.HelperSelfIdentity) ([]string, error) {
				return protocol.BuildRelaunchArguments(c, "completed", self)
			},
			measure: deps.measure,
		}
	}
	if err := deps.bound(effective, until); err != nil {
		return err
	}
	// From here the request is known: a provably clean pre-ACK refusal is sent
	// as the one refused frame (see refusalPath) instead of staying silent.
	refusal := &refusalPath{ctx: effective, until: until, clock: deps.clock, protocol: protocol, operationID: request.OperationID, emit: channels.Emit, exposed: &exposed}
	milestone, err := liveMilestone(effective, request, deps)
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
	routes, err := deps.open(effective, request, until)
	if err != nil {
		return refusal.refuse(err)
	}
	if routes == nil {
		return fail(true)
	}
	return refusal.finish(func() (err error) {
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
			logTo(borrow, "starting", "")
			defer func() {
				if err != nil {
					logTo(borrow, "failed", logCode(err))
				}
			}()
			admission, err := deps.admission(borrow, request, expected, until)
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
			// Python takes the update lock for a live predecessor BEFORE reading
			// the marker or waiting (update_lock(update) right after the route
			// opens).
			if err = admission.AcquireUpdate(effective); err != nil {
				return refusal.refuse(err)
			}
			if err = check(); err != nil {
				return err
			}
			if err = admission.Capture(effective); err != nil {
				return refusal.refuse(err)
			}
			if err = check(); err != nil {
				return err
			}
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
				err = fail(true)
				preflight.retainUnknown(err)
				return err
			}
			// The original process must be positively identified BEFORE it may
			// be told to exit; an absent PID is never inferred (Python
			// process_start check).
			if err = admission.Confirm(effective); err != nil {
				return refusal.refuse(err)
			}
			frame, err := protocol.BuildHandoff(effective, updaterdomain.WaitingForExit, nil)
			if err != nil {
				return fail(false, err)
			}
			if err = check(); err != nil {
				return err
			}
			// One actual attempt. The frame lets the desktop quit; from here
			// every failure may follow an exposed effect and is classified
			// unknown.
			exposed = true
			if err = channels.Emit(effective, until, frame); err != nil {
				return fail(true, err)
			}
			// No custody check between the frame and the observed exit: the
			// desktop quits on the frame, and its marker is expected to vanish.
			waitUntil := updaterdomain.WaitUntil(until, deps.now(), request.WaitSeconds)
			left := departure{until: updaterdomain.GoneUntil(until, waitUntil)}
			err = func() error {
				logTo(borrow, "waiting_for_exit", "")
				if err := admission.Wait(effective, waitUntil); err != nil {
					return fail(true, err)
				}
				left.asked = true
				if err := admission.Quit(effective); err != nil {
					return fail(true, err)
				}
				left.held = true
				if err := check(); err != nil {
					left.lost = true
					return err
				}
				logTo(borrow, "predecessor_exited", "")
				callback := deps.state(state{files: borrow, request: requestCopy(request), original: effective, until: until, admission: admission, milestone: milestone, readiness: readiness, execution: deps.execute, relaunch: launch, updateHeld: true})
				scoped = callback
				return settleCallback(callback, fn, check)
			}()
			deps.reopenInstalled(effective, until, borrow, request, launch, admission, scoped, left)
			return err
		})), closeRoutes)
	}())
}
