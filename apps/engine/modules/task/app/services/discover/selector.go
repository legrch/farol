package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Selector answers the Codex selector port from the discovery service.
type Selector struct{ Discover *Service }

var _ capability.CodexSelector = Selector{}

// Select is Resolve as the port asks it.
func (a Selector) Select(ctx context.Context, saved codex.Expected) (codex.Probed, error) {
	resolved, err := a.Discover.Resolve(ctx, ResolveQuery{Saved: saved})
	if err != nil {
		return codex.Probed{}, err
	}
	return resolved.Probed, nil
}
