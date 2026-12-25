package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"time"
)

// journalAdmission is the ONE JournalAdmission of the updater. Unlike
// journalObservation it is a writer admission, so it exists only for the
// post-AcquireUpdate callback scope: the helper it borrows must have actually
// acquired the update lock. Its gate is private to one execution and is
// shared by that execution's journal and rejection repositories. Reverify
// takes only the scope's native gate through helper.reverify, never this
// gate. Uncertainty is the scope's own sticky state, which readback, Close and
// a new repository cannot clear.
type journalAdmission struct {
	helper    helper
	gate      release.StateGate
	operation release.Operation
	binding   release.JournalDirectory
}

var _ repo.JournalAdmission = (*journalAdmission)(nil)

// held is the explicit proof that AcquireUpdate succeeded. The admission's
// Check verifies the update lease only when one exists, so a scope that never
// acquired it would otherwise pass. Only the post-AcquireUpdate callback state
// carries the fact; the preflight scope never does.
func (a *journalAdmission) held() bool {
	return a != nil && a.helper.state != nil && a.helper.state.updateHeld
}

func (a *journalAdmission) JournalGate() release.StateGate {
	if !a.held() {
		return nil
	}
	return a.gate
}

func (a *journalAdmission) ReverifyJournal(ctx context.Context, op release.Operation, binding release.JournalDirectory) error {
	if !a.held() || ctx == nil || op != a.operation || binding != a.binding {
		return release.JournalUnproven
	}
	return a.helper.reverify(ctx, a.helper.state.request)
}

func (a *journalAdmission) JournalUnknown(op release.Operation) bool {
	return !a.held() || op != a.operation || a.helper.unknown() != nil
}

func (a *journalAdmission) RetainJournalUnknown(release.Operation) {
	if a != nil {
		a.helper.retainUnknown(nil)
	}
}

// execution is everything the one execution step may use. The request is the
// scope's captured copy; the helper is the same custody owner.
type execution struct {
	files     client.UpdaterFiles
	request   release.HelperRequest
	until     time.Time
	helper    helper
	milestone capability.UpdaterMilestone
	readiness capability.UpdaterReadiness
	// relaunch carries the launch capabilities of the LIVE updater only. The
	// closed updater leaves it nil, so a relaunch can never resolve there: the
	// runtime refuses with launch_helper_identity before any launch effect.
	relaunch *relaunch
}

// relaunch is the pair the installation runtime needs for a relaunch. Neither
// value is request-supplied authority: arguments are built by the protocol
// owner for the already bound request, and measure observes this very process.
type relaunch struct {
	arguments func(context.Context, release.HelperSelfIdentity) ([]string, error)
	measure   func(context.Context, time.Time) (release.HelperSelfIdentity, error)
}

// executor is the seam behind helper.execute.
type executor func(context.Context, execution) (*capability.UpdaterResult, error)

// execute opens the existing journal and rejection repositories over the
// borrowed operation directory with ONE admission and ONE gate, then runs
// Milestone.Execute exactly once through the existing installation runtime.
// The launch port is the same native runtime. It is inert unless the request
// asked for relaunch AND the execution carries the live updater's relaunch
// capabilities; the closed updater refuses relaunch before any IO and supplies
// none.
func (s *Service) execute(ctx context.Context, in execution) (result *capability.UpdaterResult, err error) {
	binding, ok := bindingOf(in.files)
	if ctx == nil || in.milestone == nil || in.readiness == nil || !ok {
		return nil, fail(false)
	}
	installation := s.dependencies.Installation
	logTo(in.files, "execution_started", "")
	defer func() {
		if p := recover(); p != nil {
			logTo(in.files, "execution_failed", "helper_panicked")
			panic(p)
		}
		if err != nil {
			logTo(in.files, "execution_failed", logCode(err))
		}
	}()
	operation, directory := operationOf(in.request)
	admission := &journalAdmission{helper: in.helper, gate: s.dependencies.Gates.Gate(), operation: operation, binding: binding}
	closeOwner := func(closeFn func() error) {
		if e := closeFn(); e != nil {
			result = nil
			err = fail(true, err, e)
		}
	}
	repository, err := installation.OpenJournal(ctx, directory, operation, admission)
	if err != nil {
		return nil, err
	}
	defer closeOwner(repository.Close)
	logTo(in.files, "journal_opened", "")
	rejected, err := installation.OpenRejection(ctx, in.files, binding, operation, admission, in.until)
	if err != nil {
		return nil, err
	}
	defer closeOwner(rejected.Close)
	logTo(in.files, "rejection_opened", "")
	err = installation.Install(ctx, nativeConfig(in, repository, rejected), func(native client.UpdaterRuntime) error {
		if owner := in.helper.state; owner != nil {
			native = watched{native, owner}
		}
		executed, e := in.milestone.Execute(ctx, native, in.readiness)
		if e == nil {
			result = executed
			if executed != nil {
				logTo(in.files, executed.Phase, executed.Code)
			}
		}
		return e
	})
	if err != nil {
		result = nil
	}
	return result, err
}

// watched records on the scope what the execution asked of the slot.
type watched struct {
	client.UpdaterRuntime
	owner *state
}

func (w watched) Exchange(ctx context.Context, left, right client.HelperRecoveryEntry, leftID, rightID release.HelperIdentity) error {
	answer := w.owner.askExchange()
	err := w.UpdaterRuntime.Exchange(ctx, left, right, leftID, rightID)
	answer(err)
	return err
}

func (w watched) WritePhase(ctx context.Context, phase string) error {
	err := w.UpdaterRuntime.WritePhase(ctx, phase)
	w.owner.recordWrite(err)
	return err
}

func (w watched) RejectTarget(ctx context.Context, target release.HelperIdentity) error {
	err := w.UpdaterRuntime.RejectTarget(ctx, target)
	w.owner.recordWrite(err)
	return err
}

func (w watched) VerifyTree(ctx context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) error {
	err := w.UpdaterRuntime.VerifyTree(ctx, entry, build)
	w.owner.recordTree(err == nil)
	return err
}

func (w watched) MatchesTree(ctx context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) (bool, error) {
	match, err := w.UpdaterRuntime.MatchesTree(ctx, entry, build)
	w.owner.recordTree(match && err == nil)
	return match, err
}

func (w watched) LaunchTarget(ctx context.Context, self release.HelperSelfIdentity) error {
	w.owner.recordLaunch()
	return w.UpdaterRuntime.LaunchTarget(ctx, self)
}

func (w watched) LaunchPrevious(ctx context.Context) error {
	w.owner.recordLaunch()
	return w.UpdaterRuntime.LaunchPrevious(ctx)
}

// nativeConfig is the installation runtime's configuration for one execution.
// The launch capabilities are the live updater's alone: an execution without
// them leaves both nil, so the runtime refuses any launch.
func nativeConfig(in execution, repository repo.HelperJournalRepository, rejected store.HelperTargetRejectionRepository) client.UpdaterConfig {
	config := client.UpdaterConfig{
		Request: in.request, Files: in.files, Journal: repository, Rejection: rejected, Until: in.until,
		Reverify: in.helper.reverify, Unknown: in.helper.unknown, RetainUnknown: in.helper.retainUnknown,
	}
	config.PhaseLog = func(phase, code string) { logTo(in.files, phase, code) }
	if in.helper.state != nil {
		if live, ok := in.helper.state.admission.(interface{ QuitNote() string }); ok {
			config.QuitNote = live.QuitNote()
		}
	}
	if in.relaunch != nil {
		config.RelaunchArguments, config.MeasureSelf = in.relaunch.arguments, in.relaunch.measure
	}
	return config
}

// outcomeOf is the one reading of a clean application refusal: the direct
// failure of the execution owner, or of the original recovery owner (a live
// recover surfaces its Inspect, Recheck and Reconcile errors unchanged). Each
// owner's OWN Internal/Uncertain flags are authoritative; nothing unwraps.
func outcomeOf(err error) (phase, code string, ok bool) {
	if f, is := err.(updaterdomain.ClassifiedOutcome); is {
		return f.UpdaterOutcome()
	}
	return "", "", false
}

func cleanRefusal(err error) bool {
	_, _, ok := outcomeOf(err)
	return ok
}

// execute runs the retained Milestone exactly once, inside the
// post-AcquireUpdate callback scope. It consumes the scope's single nested
// borrow, so a second call (or a withFiles call) refuses without a second
// Execute. Custody is rechecked before and after; a failed post fence after
// Execute returned can never be a success, whatever Execute reported. A
// direct, clean application refusal is returned unchanged and retains nothing;
// every other failure is retained as sticky unknown and returned wrapped.
func (h helper) execute(ctx context.Context) (result *capability.UpdaterResult, err error) {
	if h.state == nil {
		return nil, fail(false)
	}
	o := h.state
	if err = o.begin(true); err != nil {
		return nil, err
	}
	defer o.done()
	defer func() {
		if err == nil || cleanRefusal(err) {
			return
		}
		result = nil
		o.retainUnknown(err)
		err = fail(true, err)
	}()
	if ctx == nil || !o.updateHeld || o.execution == nil || o.milestone == nil || o.readiness == nil {
		return nil, fail(false)
	}
	logTo(o.files, "execution_recheck_started", "")
	if err = h.reverify(ctx, o.request); err != nil {
		logTo(o.files, "execution_recheck_failed", logCode(err))
		return nil, err
	}
	logTo(o.files, "execution_recheck_completed", "")
	effective, cancel := o.clock.Effective(ctx, o.original, o.until)
	defer cancel()
	var executed *capability.UpdaterResult
	err = call(func() (e error) {
		executed, e = o.execution(effective, execution{
			files: o.files, request: requestCopy(o.request), until: o.until,
			helper: h, milestone: o.milestone, readiness: o.readiness, relaunch: o.relaunch,
		})
		return e
	})
	if err != nil {
		return nil, err
	}
	if executed == nil {
		return nil, fail(true)
	}
	value := *executed
	if err = h.reverify(ctx, o.request); err != nil {
		return nil, fail(true, err)
	}
	return &value, nil
}
