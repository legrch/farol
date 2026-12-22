package port

import (
	"context"
	"time"

	release "github.com/legrch/farol/modules/release/domain"
)

// The closed and live release updaters (`run-closed-release-helper` and
// `run-live-release-helper`) make exactly one attempt. These ports are their
// effects and the application owners they compose. Every failure the ports
// return keeps its own type; the updater classifies it through the methods
// below and never retries an outcome-unknown step.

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
	Binding() (binding release.JournalDirectory, ok bool)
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
	Open(context.Context, release.HelperRequest, time.Time) (UpdaterRoutes, error)
	// AdmitClosed and AdmitLive build the custody proof over borrowed routes.
	AdmitClosed(UpdaterFiles, UpdaterLease, release.HelperRequest, []byte, time.Time) (UpdaterAdmission, error)
	AdmitLive(UpdaterFiles, release.HelperRequest, []byte, time.Time) (UpdaterLiveAdmission, error)
	// Self is this process and a probe bound to it.
	Self() (int, UpdaterProbe, error)
}

// UpdaterObservation is one pre-acknowledgement read-only observation of the
// journal and installation inside a borrowed scope.
type UpdaterObservation struct {
	Directory     string
	Files         UpdaterFiles
	Binding       release.JournalDirectory
	Operation     release.Operation
	Admission     HelperJournalObservationAdmission
	Request       release.HelperRequest
	Until         time.Time
	Reverify      func(context.Context, release.HelperRequest) error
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
	Request           release.HelperRequest
	Files             UpdaterFiles
	Journal           HelperJournalRepository
	Rejection         HelperTargetRejectionRepository
	Until             time.Time
	Reverify          func(context.Context, release.HelperRequest) error
	Unknown           func() error
	RetainUnknown     func(error)
	RelaunchArguments func(context.Context, release.HelperSelfIdentity) ([]string, error)
	MeasureSelf       func(context.Context, time.Time) (release.HelperSelfIdentity, error)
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
	OpenRejection(context.Context, UpdaterFiles, release.JournalDirectory, release.Operation, JournalAdmission, time.Time) (UpdaterRejection, error)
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
	Gate() release.StateGate
}

// UpdaterCodec is the native protocol codec set.
type UpdaterCodec interface {
	HelperProtocolCodec
	HelperSlotBindingCodec
	HelperRelaunchCodec
}

// UpdaterProtocol is one bound request's protocol owner.
type UpdaterProtocol interface {
	Request(context.Context) (release.HelperRequest, error)
	BuildSlotBinding(context.Context) ([]byte, error)
	BuildHandoff(ctx context.Context, phase string, code *string) ([]byte, error)
	ValidateContinuation(context.Context, []byte) error
	BuildRelaunchArguments(ctx context.Context, completion string, self release.HelperSelfIdentity) ([]string, error)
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
	New(context.Context, release.HelperRequest, ...HelperRecoveryPolicies) (UpdaterMilestone, error)
}

// UpdaterWaits is the process-wait owner of the live updater.
type UpdaterWaits interface {
	// New binds a waiter to one probe and start token.
	New(string, ProcessProbe, ProcessWaitClock) (ProcessWaiter, error)
	// Measure observes this very process through probe and joins it on every
	// path; a clean observation refusal is a launch_helper_identity refusal.
	Measure(ctx context.Context, until time.Time, pid int, probe UpdaterProbe, clock ProcessWaitClock) (release.HelperSelfIdentity, error)
}
