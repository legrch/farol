package updater

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// departure is what the attempt knows of the predecessor after the frame.
type departure struct {
	// until bounds asking whether the old process has left.
	until time.Time
	// asked and held: the wait observed the exit, so the Quit was asked for,
	// and whether it answered. lost: a custody check failed after it.
	asked, held, lost bool
}

// reopenInstalled gives the owner the app back when the attempt ends with it
// closed: as it was found, or with a swap whose next record could not be
// written. It acts only on certainty: the old process is gone, custody holds
// and state.opens names the build. It launches once and changes nothing about
// the attempt's outcome.
func (d liveDependencies) reopenInstalled(ctx context.Context, until time.Time, borrow client.UpdaterFiles, request release.HelperRequest, launch *relaunch, admission client.UpdaterLiveAdmission, scoped *state, left departure) {
	// Without an execution nothing was exchanged.
	build, known := updaterdomain.Slot(request, 0)
	if scoped != nil {
		build, known = scoped.opens(request)
	}
	if launch == nil || d.reopen == nil || !known || left.lost || left.asked && !left.held {
		return
	}
	if !left.asked {
		if admission.Gone(ctx, left.until) != nil || admission.Quit(ctx) != nil {
			return
		}
	}
	reverify := func(ctx context.Context, current release.HelperRequest) error {
		if !sameRequest(request, current) {
			return fail(false)
		}
		if err := admission.Check(ctx); err != nil {
			return err
		}
		return d.bound(ctx, until)
	}
	if reverify(ctx, request) != nil {
		return
	}
	var unknown error
	logTo(borrow, "reopening", "")
	err := call(func() error {
		return d.reopen(ctx, client.UpdaterConfig{
			Request: requestCopy(request), Files: borrow, Until: until, Reverify: reverify,
			Unknown:           func() error { return unknown },
			RetainUnknown:     func(e error) { unknown = join(true, unknown, e) },
			PhaseLog:          func(phase, code string) { logTo(borrow, phase, code) },
			RelaunchArguments: launch.arguments, MeasureSelf: launch.measure,
		}, build)
	})
	if err != nil {
		logTo(borrow, "reopen_failed", logCode(err))
		return
	}
	logTo(borrow, "reopened", "")
}
