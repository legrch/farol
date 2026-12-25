package repo

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// JournalAdmission is borrowed from the sole Release operation owner. It must
// hold accepted byte/profile provenance, the existing exclusion domain and
// complete stopped-writer/helper proof throughout the repository lifetime.
// Reverify is bounded and must not dispatch, probe a refused/unknown original
// helper, or infer quiescence from journal contents or spawn metadata.
//
// Unknown/RetainUnknown are synchronous local state in that same owner, shared
// by every repository consumer. Retention cannot be cleared by readback, Close,
// a new adapter, or caller cancellation. These methods perform no IO.
type JournalAdmission interface {
	// JournalGate returns the same borrowed gate for every consumer. It is a
	// local accessor, not a new lock domain; callbacks below never reenter it.
	JournalGate() release.StateGate
	ReverifyJournal(context.Context, release.Operation, release.JournalDirectory) error
	JournalUnknown(release.Operation) bool
	RetainJournalUnknown(release.Operation)
}

// HelperJournalObservationAdmission borrows the original operation's gate and
// retained uncertainty for existing-only preflight. It deliberately does not
// implement JournalAdmission: no stopped-writer or exclusion proof is implied.
// Reverify checks actual route/slot custody and never reenters JournalGate.
type HelperJournalObservationAdmission interface {
	JournalGate() release.StateGate
	ReverifyHelperJournalObservation(context.Context, release.Operation, release.JournalDirectory) error
	JournalUnknown(release.Operation) bool
	RetainJournalUnknown(release.Operation)
}
