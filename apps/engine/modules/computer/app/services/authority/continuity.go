package authority

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// errContinuity is the closed failure for a record that cannot be read as one
// consistent state. It names no cause.
var errContinuity = errors.New("computer continuity status unavailable")

// pendingContinuity reports a change of a folder's identity that still restricts
// or is still recorded. A record that cannot be read is pending, and so is one
// with a recorded delivery claim or with more than one change under way.
func pendingContinuity(ctx context.Context, custody repo.ContinuityCustody) (bool, error) {
	if custody == nil || ctx == nil || ctx.Err() != nil {
		return true, errContinuity
	}
	state, err := custody.TransitionStatus(ctx)
	if err != nil {
		return true, err
	}
	if state.Delivery != "not_recorded" {
		return true, errContinuity
	}
	recorded := 0
	for _, entry := range state.Journal.Entries {
		if entry.DischargedBy == "" && entry.Phase != journal.Committed && entry.Phase != journal.Refused {
			recorded++
		}
	}
	if recorded > 1 {
		return true, errContinuity
	}
	return state.Restricted || recorded == 1, nil
}
