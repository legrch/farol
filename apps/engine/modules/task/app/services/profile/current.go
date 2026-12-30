package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CurrentCommand joins a current selection to its initiating Chat turn.
// Authority is constructed only after the lifetime accepted the selection.
type CurrentCommand struct {
	Authority  func() (client.ProfileAuthority, error)
	Selection  client.ProfileSelection
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

// Current joins Task's immutable selection authority to the actual retained
// Chat parent and begins over the existing selector, owner and lazy client.
func (s *Selector) Current(ctx context.Context, c CurrentCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	selected, err := c.Authority()
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	source := &Source{selection: selected, profile: s.profile, original: c.Parent}
	source, err = source.selectParent(ctx, c.ChatHandle)
	if err != nil {
		return nil, s.profile.d.Classify(err)
	}
	return s.Begin(ctx, BeginCommand{Selection: c.Selection, Authority: source, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent})
}
