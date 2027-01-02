package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Acknowledged answers the receipt of the publication in force now, only where it
// is of the asked Computer generation. A record whose fence was advanced was
// withdrawn and is answered to nobody. The answer is a look: whoever uses the
// receipt takes its Lease, which checks it again at every use.
func (s *Capability) Acknowledged(ctx context.Context, generation uint64) (identity.Publication, error) {
	if ctx == nil || ctx.Err() != nil {
		return identity.Publication{}, s.disclosed(false, workspace.Unavailable())
	}
	var found identity.Publication
	err := s.WithCurrent(ctx, func(held publication.Current) error {
		p := held.Known
		if held.Unknown || held.Exhausted || held.Withdrawing || p == nil || p.Publication.Fence != strconv.FormatUint(held.Revision, 10) ||
			p.Approval.Generation != generation {
			return workspace.Unavailable()
		}
		found = p.Publication
		return nil
	})
	if err != nil {
		return identity.Publication{}, s.disclosed(false, err)
	}
	return found, nil
}
