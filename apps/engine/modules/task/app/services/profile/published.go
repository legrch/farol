package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// PublishedCommand joins a live publication to its initiating Chat turn. Origin
// is that of the publication: composition reads it from the publication, never
// from a request, and only this lifetime's own is selected over.
type PublishedCommand struct {
	Origin     codex.ProfileOrigin
	Source     client.ProfilePublication
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

// Published begins over the current selection of a publication. It introduces no
// engine, reverse RPC or disk cache.
func (s *Selector) Published(ctx context.Context, c PublishedCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	if !s.profile.own(c.Origin) {
		return nil, s.profile.d.Classify(task.ErrIdentity)
	}
	selected, authority, err := c.Source.Follow(ctx, s.profile.available)
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	return s.Current(ctx, CurrentCommand{Authority: authority, Selection: selected, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent})
}
