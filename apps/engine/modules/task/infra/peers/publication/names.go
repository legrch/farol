package publication

import (
	"context"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Names reports that the publication as it is now selects this binding for the
// host. It takes no scratch directory, so it opens none.
func (p Client) Names(ctx context.Context, hostID string, binding task.Binding) bool {
	if p.published == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	named := false
	err := p.published.WithCurrent(ctx, func(held publicationpeer.Current) error {
		current := Selected(held.Carried).Codex
		if err := readable(held, current != nil); err != nil {
			return err
		}
		selected := current.Selection.Binding
		selected.HostID = hostID
		named = selected.Same(binding)
		return nil
	})
	return err == nil && named
}
