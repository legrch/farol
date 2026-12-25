package store

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperJournalObservationReader is only the existing bounded physical reader.
// Composition must obtain it without weakening the original JournalAdmission.
// In particular a pre-ACK observation cannot manufacture a writer admission.
type HelperJournalObservationReader interface {
	ReadHelper(context.Context) (*release.JournalView, error)
}
