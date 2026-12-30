package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// BeginCommand comes from trusted current host and settings composition. It
// carries no caller-selected coding Task identity or epoch.
type BeginCommand struct {
	Selection  client.ProfileSelection
	Authority  peer.Authority
	Delivery   peer.Delivery
	ChatHandle string
	Parent     task.Parent
}

type BeginResult struct{ HandleID string }

// Begin creates independent coding identities. Chat's task epoch, turn
// generation and caller-supplied IDs are not an admission authority source.
// It opens no provider connection and publishes no durable Task intention.
func (s *Selector) Begin(ctx context.Context, c BeginCommand) (*BeginResult, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	d := s.profile.d
	if d.Missing(c.Authority) {
		return nil, d.Refuse("TASK_RUNTIME_AUTHORITY_UNAVAILABLE")
	}
	if d.Missing(c.Selection) {
		return nil, d.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	if err := c.Authority.Recheck(ctx, c.Selection.Binding()); err != nil {
		return nil, d.Classify(err)
	}
	var ids [4]string
	for n := range ids {
		id, err := s.d.NewID()
		if err != nil {
			return nil, d.Refuse("TASK_RUNTIME_UNAVAILABLE")
		}
		ids[n] = id
	}
	id, _, err := s.publish(ctx, capability.ProfileTurn{
		Scope:     task.CurrentBinding{OwnerID: d.OwnerID, SessionID: ids[0], TaskID: ids[1], TaskEpoch: 1, ParticipantID: ids[2], TurnID: ids[3]},
		Selection: c.Selection, Authority: c.Authority, Delivery: c.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent,
	}, false)
	if err != nil {
		return nil, err
	}
	return &BeginResult{HandleID: id}, nil
}
