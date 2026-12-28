package client

import (
	"context"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// The closed and live release updaters (`run-closed-release-helper` and
// `run-live-release-helper`) make exactly one attempt. These ports are their
// native effects. Every failure the ports return keeps its own type; the
// updater classifies it through domain/updater and never retries an
// outcome-unknown step.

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
	// Gone establishes, by the bound, that the original process is no more
	// when Wait did not. After it succeeds Quit is allowed.
	Gone(context.Context, time.Time) error
	// QuitNote is the diagnostic drain note Quit observed, if any.
	QuitNote() string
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

// OwnedExchange lends the promotion and installation locks to one measured
// child. Inspect runs under both original deadlines before any launch.
// Before runs after the start but before the first request byte.
// Confirm receives the same child and its EOF-sealed ACK. Success proves
// continuation was written and closed, never that the helper exited.
type OwnedExchange interface {
	Exchange(ctx context.Context, request []byte, lease release.HelperIdentity, target release.Build,
		inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error,
		confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error
}

// ClosedProcess reports only the original child, after both exit and stdout
// EOF. A deadline must not trigger termination, a second wait or another start.
type ClosedProcess interface {
	WaitClosed(context.Context, release.HelperSelfIdentity) (ClosedExit, error)
}

type ClosedExit struct {
	Helper release.HelperSelfIdentity
	Code   *int
	Signal string
	Output []byte
}

// LiveProcess is one attempt to hand a request to the live helper of the build
// that runs now. An updater.NotStarted error proves that no process ever ran;
// after any other failure the outcome is unknown.
type LiveProcess interface {
	// Exchange starts at most one helper, sends it the request and returns the
	// acknowledgement, which is complete up to the end of its channel. Inspect runs
	// once the image was measured, right before the start. Named runs at once after
	// the start with the process ID, also when the context has just ended. Before
	// runs once the process start was measured. No byte of the request is sent
	// unless all of them succeed. No failure and no cancelled context ends the
	// helper.
	Exchange(ctx context.Context, request []byte, running release.Build, inspect func(context.Context) error, named func(pid int64) error,
		before func(context.Context, release.HelperSelfIdentity) error) ([]byte, error)
	// WaitClosed reports the exit of that helper, after its executable was
	// measured again.
	ClosedProcess
	// Close releases the image of the helper. The helper itself goes on.
	Close() error
}

// HelperKeeper says whether the launcher could keep a helper now.
type HelperKeeper interface{ Available() bool }

// HelperLifetime keeps what outlives the desktop, its launcher, for the helper:
// macOS may otherwise end the helper together with the application that quits.
type HelperLifetime interface {
	HelperKeeper
	// Retain returns once the launcher confirmed this very helper.
	Retain(context.Context, release.HelperRequest, release.HelperSelfIdentity) error
}

// HelperAccount is the home directory of the account that runs this process,
// from the account database and never from the environment.
type HelperAccount interface {
	Home(context.Context) (string, error)
}
