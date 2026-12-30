package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type BeginCommand struct {
	ChatHandle string
	Parent     task.Parent
}

type BeginResult struct{ HandleID string }

// Begin creates independent coding identities. Chat's task epoch, turn
// generation and caller-supplied IDs are not an admission authority source.
// It opens no provider connection and publishes no durable Task intention.
func (start Start) Begin(ctx context.Context, c BeginCommand) (*BeginResult, error) {
	s := start.Selector
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	d := s.profile.d
	if !s.profile.own(start.Origin) {
		return nil, d.Classify(task.ErrIdentity)
	}
	selected, construct, err := start.Source.Follow(ctx, s.profile.available)
	if err != nil {
		return nil, d.Classify(err)
	}
	if d.Missing(selected) {
		return nil, d.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	grant, err := construct()
	if err != nil {
		return nil, d.Classify(err)
	}
	if d.Missing(grant) {
		return nil, d.Refuse("TASK_RUNTIME_AUTHORITY_UNAVAILABLE")
	}
	source := &Source{selection: grant, profile: s.profile, original: c.Parent}
	source, err = source.selectParent(ctx, c.ChatHandle)
	if err != nil {
		return nil, d.Classify(err)
	}
	if err = source.Recheck(ctx, selected.Binding()); err != nil {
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
	id, err := s.publish(ctx, capability.ProfileTurn{
		Scope:     task.CurrentBinding{OwnerID: d.OwnerID, SessionID: ids[0], TaskID: ids[1], TaskEpoch: 1, ParticipantID: ids[2], TurnID: ids[3]},
		Selection: selected, Authority: source, Delivery: start.Delivery, ChatHandle: c.ChatHandle, Parent: c.Parent,
	}, nil)
	if err != nil {
		return nil, err
	}
	return &BeginResult{HandleID: id}, nil
}

// Start binds the selector to the origin and live reader of one publication.
type Start struct {
	Selector *Selector
	Origin   codex.ProfileOrigin
	Source   client.ProfilePublication
	Delivery peer.Delivery
}
