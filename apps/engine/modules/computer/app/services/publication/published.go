package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// PublishedQuery names the Computer generation a publication is asked for.
type PublishedQuery struct{ Generation uint64 }

// PublishedResult is the receipt of the publication in force at it.
type PublishedResult struct{ Publication wire.Publication }

// Published answers the receipt of the publication in force now, only where it
// is of the queried Computer generation. A record whose fence was advanced was
// withdrawn and is answered to nobody. The answer is a look: whoever uses the
// receipt takes its Lease, which checks it again at every use.
func (s *Service) Published(ctx context.Context, q PublishedQuery) (*PublishedResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.disclosed(false, s.unavailable())
	}
	var found wire.Publication
	err := Borrow(s).WithCurrent(ctx, func(held rules.Current) error {
		p := held.Known
		if held.Unknown || held.Exhausted || held.Withdrawing || p == nil || p.Publication.Fence != strconv.FormatUint(held.Revision, 10) ||
			p.Approval.Generation != q.Generation {
			return s.unavailable()
		}
		found = p.Publication
		return nil
	})
	if err != nil {
		return nil, s.disclosed(false, err)
	}
	return &PublishedResult{Publication: found}, nil
}
