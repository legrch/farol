package port

import (
	"context"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

// ContinuityCustody is the consumer-owned view of the protected original WAL
// for the continuity-status read. It is diagnostic custody only, never
// authority: matching historical settings bytes or a terminal certificate
// never constitutes current authority.
type ContinuityCustody interface {
	TransitionStatus(context.Context) (journal.Custody, error)
	CurrentContinuityQualified(context.Context) error
}
