package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Retired answers what an update asks of the records an earlier release left.
type Retired struct{ Records repo.RetiredMutations }

type SettledQuery struct{}
type SettledResult struct{ Settled bool }

// Settled says whether none of those records is prepared or of an unknown
// outcome: an update replaces nothing over one that is.
func (r Retired) Settled(ctx context.Context, _ SettledQuery) (*SettledResult, error) {
	settled, err := r.Records.Settled(ctx)
	if err != nil {
		return nil, err
	}
	return &SettledResult{Settled: settled}, nil
}
