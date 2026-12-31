package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// handoffRead marks the observing client among the owned ones.
const handoffRead = "handoff-read"

// prepare builds the inert turn under the gate. Only a complete route may
// publish its client. The write guard retains this exact association.
func (h *Handoff) prepare(ctx context.Context, in capability.HandoffScope, slot **bound, route repo.SelectedJournal, auth authority, effects bool) (capability.HandoffTurn, error) {
	s := h.profile
	if s.d.Closed.Load() {
		return nil, task.ErrUnavailable
	}
	selected := *slot
	if selected == nil {
		selected = &bound{scope: in.Turn, grant: in.Grant}
		if err := selected.open(ctx, s, effects); err != nil {
			return nil, err
		}
		defer s.closeUnregistered(ctx, selected.client)
	}
	turn, err := h.turns.Build(route, selected.client, auth, effects)
	if err != nil {
		return nil, err
	}
	if *slot == nil {
		purpose := handoffRead
		if effects {
			purpose = in.Turn.TaskID
		}
		s.clients[selected.client] = registration{purpose: purpose}
		*slot = selected
	}
	selected.grant = in.Grant
	return turn, nil
}

// open constructs an inert client. The caller registers it after composition.
func (b *bound) open(ctx context.Context, s *Service, effects bool) error {
	client, err := s.d.Clients.Open(b.grant.Selection, func(ctx context.Context, binding task.Binding) error {
		s.d.Gate.Lock()
		grant := b.grant
		s.d.Gate.Unlock()
		return s.asking(grant, "", "").Recheck(ctx, binding)
	}, func(ctx context.Context, intent task.Intent) error {
		if !effects {
			return task.ErrUnsupported
		}
		return s.recheckDispatch(ctx, intent, b)
	})
	if err != nil || client == nil || s.clients[client].purpose != "" {
		s.closeUnregistered(ctx, client)
		if errors.Is(err, task.ErrUnknown) {
			return task.ErrUnknown
		}
		return task.ErrUnavailable
	}
	b.client = client
	return nil
}
