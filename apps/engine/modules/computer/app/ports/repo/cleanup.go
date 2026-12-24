package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ScratchCleanupAdmission is permission to execute only when Status is
// MutationAdmitted. An existing record, including Prepared, is observation.
type ScratchCleanupAdmission struct {
	Status MutationAdmissionStatus
	Record *mutation.ScratchCleanupState
}

// ScratchCleanupRepository binds a cleanup attempt to its durable creation.
// Neither admission nor a stored record supplies current authority or process
// exclusion. A failed admission or terminal save must never be retried.
type ScratchCleanupRepository interface {
	AdmitScratchCleanup(context.Context, *mutation.ScratchCleanupState) (ScratchCleanupAdmission, error)
	LoadScratchCleanup(context.Context, mutation.ScratchCleanupBinding) (*mutation.ScratchCleanupState, error)
	SaveScratchCleanup(context.Context, *mutation.ScratchCleanupState) error
}

type ScratchFileCleanupAdmission struct {
	Status MutationAdmissionStatus
	Record *mutation.ScratchFileCleanupState
}

// The exact creation and file terminals are checked under the same writer
// lock as admission. Existing records are observation only, never a retry.
type ScratchFileCleanupRepository interface {
	AdmitScratchFileCleanup(context.Context, *mutation.ScratchFileCleanupState) (ScratchFileCleanupAdmission, error)
	LoadScratchFileCleanup(context.Context, mutation.ScratchFileInventory) (*mutation.ScratchFileCleanupState, error)
	SaveScratchFileCleanup(context.Context, *mutation.ScratchFileCleanupState) error
}
