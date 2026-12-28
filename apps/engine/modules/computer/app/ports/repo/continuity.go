package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// ContinuityCustody is the consumer-owned view of the protected original WAL
// for the question whether a folder change is still recorded. It is diagnostic custody only, never
// authority: matching historical settings bytes or a terminal certificate
// never constitutes current authority.
type ContinuityCustody interface {
	TransitionStatus(context.Context) (journal.Custody, error)
}
