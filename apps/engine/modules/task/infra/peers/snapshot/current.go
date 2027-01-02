package snapshot

import (
	"context"
	"errors"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Current copies the selection in ONE visit of the publication, then binds it to
// this read's host and scratch. The visit takes only the root's fence and state
// gates and performs no IO, clock callback, Task or Chat reentry or wait on the
// effects gate. Known identical metadata may be republished without replacing a
// retained Task client; a withdrawn or unknown root cannot.
func (p Client) Current(ctx context.Context, hostID, scratch string) (selectionclient.AuthoritySnapshot, error) {
	var snapshot, none selectionclient.AuthoritySnapshot
	// An ended caller or a route that names no read visits nothing.
	if p.published == nil || p.valid == nil || p.selectRoute == nil || ctx == nil || ctx.Err() != nil || !task.ReadRoute(p.valid, hostID, scratch) {
		return none, domain.ErrUnavailable
	}
	err := p.published.WithCurrent(ctx, func(held publicationpeer.Current) error {
		selected, err := p.selectRoute(held)
		if err != nil {
			return err
		}
		if selected == nil {
			return domain.ErrUnavailable
		}
		snapshot = *selected
		return nil
	})
	if errors.Is(err, publicationpeer.ErrUnavailable) {
		err = domain.ErrUnavailable
	}
	if err != nil {
		return none, err
	}
	return snapshot.WithRoute(hostID, scratch), nil
}
