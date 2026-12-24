package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperInstallationRuntime extends the recovery port for admitted apply and
// rollback. Construction, parsed input and these values grant no authority:
// trusted composition retains the same real route/lease/slot/admission owner.
type HelperInstallationRuntime interface {
	HelperRecoveryRuntime
	// Prepare creates only the original prepared journal from confirmed absence
	// using the existing repository's original owner and CAS witness. An existing
	// record is never adopted, replaced or replayed, even if its values match.
	Prepare(context.Context) error
	// RejectTarget durably binds the fixed failed.app directory's measured
	// identity to this operation. Rejected bytes cannot attest as a target tree.
	RejectTarget(context.Context, release.HelperIdentity) error
}

// HelperInstallationObservation exposes no effect-capable repository. ReadJournal
// returns independent values from ReadHelper, including a confirmed-absence CAS
// witness. The witness is observational and never authorizes a write or retry.
type HelperInstallationObservation interface {
	HelperRecoveryObservation
	ReadJournal(context.Context) (*release.JournalView, error)
}

// UpdaterObservation is one pre-acknowledgement read-only observation of the
// journal and installation inside a borrowed scope.
type UpdaterObservation struct {
	Directory     string
	Files         UpdaterFiles
	Binding       release.JournalDirectory
	Operation     release.Operation
	Admission     repo.HelperJournalObservationAdmission
	Request       release.HelperRequest
	Until         time.Time
	Reverify      func(context.Context, release.HelperRequest) error
	Unknown       func() error
	RetainUnknown func(error)
}

// UpdaterConfig is the installation runtime of one execution.
type UpdaterConfig struct {
	QuitNote          string
	PhaseLog          func(phase, code string)
	Request           release.HelperRequest
	Files             UpdaterFiles
	Journal           repo.HelperJournalRepository
	Rejection         store.HelperTargetRejectionRepository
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
	HelperRollbackRelaunchEffects
}

// UpdaterInstallation is the journal, rejection and installation runtime
// infrastructure over borrowed routes.
type UpdaterInstallation interface {
	Observe(context.Context, UpdaterObservation, func(HelperInstallationObservation) error) error
	OpenJournal(context.Context, string, release.Operation, repo.JournalAdmission) (repo.UpdaterJournal, error)
	OpenRejection(context.Context, UpdaterFiles, release.JournalDirectory, release.Operation, repo.JournalAdmission, time.Time) (store.UpdaterRejection, error)
	Install(context.Context, UpdaterConfig, func(UpdaterRuntime) error) error
	// Reopen launches the build an abandoned helper left installed: once, after
	// verifying it in the permanent slot. It reads and writes no journal.
	Reopen(context.Context, UpdaterConfig, release.HelperBuild) error
}
