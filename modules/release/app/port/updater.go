package port

import (
	"context"
	"errors"
	"time"

	release "github.com/legrch/farol/modules/release/domain"
)

// The closed and live release updaters (`run-closed-release-helper` and
// `run-live-release-helper`) make exactly one attempt. These ports are their
// effects and the application owners they compose. Every failure the ports
// return keeps its own type; the updater classifies it through the methods
// below and never retries an outcome-unknown step.

// UpdaterFailure is the one outer failure of an updater step. Its causes stay
// private; Uncertain is the updater's own reading of them.
type UpdaterFailure struct {
	uncertain bool
	cause     error
}

func (e *UpdaterFailure) Error() string { return "release_closed_helper_refused_or_unknown" }
func (e *UpdaterFailure) Unwrap() error { return e.cause }

// Uncertain reports whether the failure may follow an effect.
func (e *UpdaterFailure) Uncertain() bool { return e.uncertain }

// UpdaterClassified is a failure type that answers the updater's certainty
// rule itself. UpdaterUnknown is true for a nil receiver.
type UpdaterClassified interface {
	error
	UpdaterUnknown() bool
}

// UpdaterRefusal is a failure type that can be a clean pre-acknowledgement
// refusal. UpdaterRefusal reads the direct failure only and never unwraps; ok
// is false for a nil receiver and for every internal or uncertain failure.
type UpdaterRefusal interface {
	error
	UpdaterRefusal() (phase, code string, ok bool)
}

// UpdaterOutcome is an application failure that the updater reports as the
// execution's own refusal: the execution and the recovery owners only.
type UpdaterOutcome interface {
	error
	UpdaterOutcome() (phase, code string, ok bool)
}

type updaterLogged interface {
	UpdaterLogCode() (string, bool)
}

// UpdaterFail wraps causes in one UpdaterFailure. A wrapped or joined native
// or callback failure is never downgraded to a refusal; an oversized or cyclic
// graph, a typed-nil cause and an unclassified cause are uncertain. Only the
// two context sentinels and the classified failure types can stay certain.
func UpdaterFail(uncertain bool, causes ...error) error {
	pending := append([]error(nil), causes...)
	for remaining := 128; !uncertain && len(pending) > 0; remaining-- {
		if remaining == 0 {
			uncertain = true
			break
		}
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if e == nil {
			continue
		}
		if uncertain = updaterUnknown(e); uncertain {
			break
		}
		switch f := e.(type) {
		case interface{ Unwrap() []error }:
			children := f.Unwrap()
			if len(children) > remaining {
				uncertain = true
				continue
			}
			pending = append(pending, children...)
		case interface{ Unwrap() error }:
			pending = append(pending, f.Unwrap())
		}
	}
	return &UpdaterFailure{uncertain: uncertain, cause: errors.Join(causes...)}
}

func updaterUnknown(e error) bool {
	switch f := e.(type) {
	case *UpdaterFailure:
		return f == nil || f.uncertain
	case *ProcessProbeFailure:
		return f == nil || f.Kind != ProcessProbeUnknown && f.Kind != ProcessProbeInput
	case *HelperRecoveryFailure:
		return f == nil || f.Uncertain || f.Internal
	case UpdaterClassified:
		return f.UpdaterUnknown()
	case interface{ Unwrap() []error }, interface{ Unwrap() error }:
		// An opaque wrapper may conceal a native failure beside a refusal.
		return true
	}
	return e != context.Canceled && e != context.DeadlineExceeded
}

// UpdaterJoin is nil without a non-nil cause, otherwise UpdaterFail.
func UpdaterJoin(uncertain bool, causes ...error) error {
	for _, e := range causes {
		if e != nil {
			return UpdaterFail(uncertain, causes...)
		}
	}
	return nil
}

// UpdaterBound enforces the fixed absolute bound even when a context's timer
// or Err lags. A nil context or a zero bound is refused.
func UpdaterBound(ctx context.Context, until time.Time, now func() time.Time) error {
	if ctx == nil || until.IsZero() {
		return UpdaterFail(false)
	}
	var late error
	if !now().Before(until) {
		late = context.DeadlineExceeded
	}
	if d, ok := ctx.Deadline(); ok && !now().Before(d) {
		late = context.DeadlineExceeded
	}
	return UpdaterJoin(false, ctx.Err(), context.Cause(ctx), late)
}

// UpdaterLogCode is the code a helper log record carries for err: the first
// execution failure's code, else the first recovery failure's code, else
// helper_failed. It never logs native errors, request data or paths.
func UpdaterLogCode(err error) string {
	var execution updaterLogged
	if errors.As(err, &execution) {
		if code, ok := execution.UpdaterLogCode(); ok {
			return code
		}
	}
	var native *HelperRecoveryFailure
	if errors.As(err, &native) && native != nil {
		return native.Code
	}
	return "helper_failed"
}

// UpdaterInput is the one-shot request transport. Read and Close take the
// original absolute bound; ownership moved to it when it was taken.
type UpdaterInput interface {
	Read(context.Context, time.Time) ([]byte, error)
	Close() error
}

// UpdaterChannels is the closed updater's acknowledgement and continuation.
type UpdaterChannels interface {
	Emit(context.Context, time.Time, []byte) error
	AwaitContinue(context.Context, time.Time) ([]byte, error)
	Close() error
}

// UpdaterAck is the live updater's acknowledgement; it has no continuation.
type UpdaterAck interface {
	Emit(context.Context, time.Time, []byte) error
	Close() error
}

// UpdaterLease is the closed updater's borrowed promotion lease. Borrow runs
// fn while the exact inherited descriptor is pinned and still close-on-exec;
// the updater never adopts, duplicates or closes it.
type UpdaterLease interface {
	Borrow(fn func() error) error
}

// UpdaterFiles is the opaque borrowed route set of one scope. Only the
// infrastructure that produced it reads its descriptors.
type UpdaterFiles interface {
	// Binding is the journal's expected directory binding: the pinned
	// operation directory beneath the update directory. ok is false when no
	// operation directory is borrowed.
	Binding() (binding JournalDirectory, ok bool)
	// Log appends one best-effort diagnostic record under the borrowed
	// operation directory. It never changes an outcome.
	Log(phase, code string)
}

// UpdaterRoutes holds the pinned helper routes until Close. WithFiles borrows
// them for one synchronous callback.
type UpdaterRoutes interface {
	WithFiles(context.Context, func(UpdaterFiles) error) error
	Close() error
}

// UpdaterAdmission is the closed custody proof. Each phase is one attempt;
// Check proves custody for the phase reached so far.
type UpdaterAdmission interface {
	Check(context.Context) error
	AcquireUpdate(context.Context) error
	Close() error
}

// UpdaterLiveAdmission adds the live-predecessor phases.
type UpdaterLiveAdmission interface {
	UpdaterAdmission
	// Capture reads the original running marker once.
	Capture(context.Context) error
	// Confirm positively identifies the original process.
	Confirm(context.Context) error
	// Wait observes that exact process exit within the given bound.
	Wait(context.Context, time.Time) error
	// Quit acquires the promotion lease after the observed exit.
	Quit(context.Context) error
}

// UpdaterProbe observes one process and joins that original observation.
type UpdaterProbe interface {
	ProcessProbe
	Join() error
}

// UpdaterCustody is the updater's native custody. The take methods wrap the
// fixed inherited descriptors (closed: fd3 request, fd4 ACK, fd5 lease, fd6
// continuation; live: fd3 request, fd4 ACK); ownership of every transport
// moves on call, including failure.
type UpdaterCustody interface {
	TakeClosed() (UpdaterInput, UpdaterChannels, UpdaterLease, error)
	TakeLive() (UpdaterInput, UpdaterAck, error)
	// Open pins the request's existing helper routes until the original bound.
	Open(context.Context, HelperRequest, time.Time) (UpdaterRoutes, error)
	// AdmitClosed and AdmitLive build the custody proof over borrowed routes.
	AdmitClosed(UpdaterFiles, UpdaterLease, HelperRequest, []byte, time.Time) (UpdaterAdmission, error)
	AdmitLive(UpdaterFiles, HelperRequest, []byte, time.Time) (UpdaterLiveAdmission, error)
	// Self is this process and a probe bound to it.
	Self() (int, UpdaterProbe, error)
}

// UpdaterObservation is one pre-acknowledgement read-only observation of the
// journal and installation inside a borrowed scope.
type UpdaterObservation struct {
	Directory     string
	Files         UpdaterFiles
	Binding       JournalDirectory
	Operation     release.Operation
	Admission     HelperJournalObservationAdmission
	Request       HelperRequest
	Until         time.Time
	Reverify      func(context.Context, HelperRequest) error
	Unknown       func() error
	RetainUnknown func(error)
}

// UpdaterJournal is the opened operation journal; Close releases it.
type UpdaterJournal interface {
	HelperJournalRepository
	Close() error
}

// UpdaterRejection is the opened target rejection record; Close releases it.
type UpdaterRejection interface {
	HelperTargetRejectionRepository
	Close() error
}

// UpdaterConfig is the installation runtime of one execution.
type UpdaterConfig struct {
	QuitNote          string
	PhaseLog          func(phase, code string)
	Request           HelperRequest
	Files             UpdaterFiles
	Journal           HelperJournalRepository
	Rejection         HelperTargetRejectionRepository
	Until             time.Time
	Reverify          func(context.Context, HelperRequest) error
	Unknown           func() error
	RetainUnknown     func(error)
	RelaunchArguments func(context.Context, HelperSelfIdentity) ([]string, error)
	MeasureSelf       func(context.Context, time.Time) (HelperSelfIdentity, error)
}

// UpdaterRuntime is the admitted installation runtime with its read-only
// projection and relaunch effects.
type UpdaterRuntime interface {
	HelperInstallationRuntime
	HelperInstallationObservation
	HelperRelaunchEffects
}

// UpdaterInstallation is the journal, rejection and installation runtime
// infrastructure over borrowed routes.
type UpdaterInstallation interface {
	Observe(context.Context, UpdaterObservation, func(HelperInstallationObservation) error) error
	OpenJournal(context.Context, string, release.Operation, JournalAdmission) (UpdaterJournal, error)
	OpenRejection(context.Context, UpdaterFiles, JournalDirectory, release.Operation, JournalAdmission, time.Time) (UpdaterRejection, error)
	Install(context.Context, UpdaterConfig, func(UpdaterRuntime) error) error
}

// UpdaterClock is wall time, a cancelable sleep and the effective context of
// one bounded step: ctx bounded by until that also ends with original.
type UpdaterClock interface {
	ProcessWaitClock
	Effective(ctx, original context.Context, until time.Time) (context.Context, context.CancelFunc)
}

// UpdaterGates returns a fresh private gate on each call.
type UpdaterGates interface {
	Gate() StateGate
}

// UpdaterCodec is the native protocol codec set.
type UpdaterCodec interface {
	HelperProtocolCodec
	HelperSlotBindingCodec
	HelperRelaunchCodec
}

// UpdaterProtocol is one bound request's protocol owner.
type UpdaterProtocol interface {
	Request(context.Context) (HelperRequest, error)
	BuildSlotBinding(context.Context) ([]byte, error)
	BuildHandoff(ctx context.Context, phase string, code *string) ([]byte, error)
	ValidateContinuation(context.Context, []byte) error
	BuildRelaunchArguments(ctx context.Context, completion string, self HelperSelfIdentity) ([]string, error)
}

// UpdaterProtocols binds one captured request.
type UpdaterProtocols interface {
	Bind(context.Context, []byte) (UpdaterProtocol, error)
}

// UpdaterReadiness is the opaque pre-acknowledgement readiness of one
// Milestone; only that Milestone reads it.
type UpdaterReadiness interface{}

// UpdaterResult is an observed terminal policy value of one execution.
type UpdaterResult struct{ Phase, Code string }

// UpdaterMilestone is the execution owner of one immutable request.
type UpdaterMilestone interface {
	Inspect(context.Context, HelperInstallationObservation) (UpdaterReadiness, error)
	Execute(context.Context, UpdaterRuntime, UpdaterReadiness) (*UpdaterResult, error)
}

// UpdaterMilestones constructs a Milestone; recovery is the policy owner of a
// recover request only.
type UpdaterMilestones interface {
	New(context.Context, HelperRequest, ...HelperRecoveryPolicies) (UpdaterMilestone, error)
}

// UpdaterWaits is the process-wait owner of the live updater.
type UpdaterWaits interface {
	// New binds a waiter to one probe and start token.
	New(string, ProcessProbe, ProcessWaitClock) (ProcessWaiter, error)
	// Measure observes this very process through probe and joins it on every
	// path; a clean observation refusal is a launch_helper_identity refusal.
	Measure(ctx context.Context, until time.Time, pid int, probe UpdaterProbe, clock ProcessWaitClock) (HelperSelfIdentity, error)
}
