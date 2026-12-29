package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// slot seals the source and exact reference for the lifetime. Its client is
// owned by the same map and Close, a failed selection included.
type slot struct {
	source, snapshot, selected, reader any
	err                                error
}

// Reads hands the selected-read service one lifetime and the publication that
// is claimed from it over the service's own scratch.
type Reads struct {
	// Published reports that composition holds a publication at all.
	Published bool
	// Open opens the lifetime and returns the claim over a scratch. It answers
	// no lifetime when none was opened.
	Open func() (*Service, func(store.SelectedScratch) ClaimCommand, error)
	// Port shapes the reader a claim hands back.
	Port     func(any) clientport.SelectedReader
	lifetime *Service
	claim    func(store.SelectedScratch) ClaimCommand
}

var (
	_ capability.SelectedProfiles = (*Reads)(nil)
	_ capability.SelectedSource   = (*Reads)(nil)
)

// OpenSelected opens nothing without a publication. A lifetime returned beside
// an error is still retained, so the caller closes it.
func (r *Reads) OpenSelected(context.Context) (capability.SelectedSource, error) {
	if !r.Published {
		return nil, task.ErrUnavailable
	}
	lifetime, claim, err := r.Open()
	if lifetime == nil {
		return nil, err
	}
	r.lifetime, r.claim = lifetime, claim
	return r, err
}

// Select claims the lifetime's one read over this scratch and says whether a
// refusal preceded any provider client attempt.
func (r *Reads) Select(ctx context.Context, root store.SelectedScratch) (capability.SelectedSelection, error) {
	claimed, err := r.lifetime.Claim(ctx, r.claim(root))
	var reader any
	if claimed != nil {
		reader = claimed.Reader
	}
	selected := capability.SelectedSelection{Reader: r.Port(reader)}
	claim, _ := r.lifetime.Unattempted(ctx, UnattemptedQuery{Selected: reader != nil, Failure: err})
	selected.Unattempted = claim.Unattempted
	return selected, err
}

// Close retires the lifetime that was opened for the read.
func (r *Reads) Close(ctx context.Context) error {
	_, err := r.lifetime.Close(ctx, CloseCommand{})
	return err
}
