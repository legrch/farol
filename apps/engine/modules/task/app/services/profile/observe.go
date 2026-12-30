package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (h *Handoff) Read(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) error {
	if err := h.profile.seal(ctx, &in); err != nil {
		return err
	}
	reused, err := h.observe(ctx, in, read)
	if reused && errors.Is(err, task.ErrUnknown) && ctx.Err() == nil {
		// The client may have lost its connection long before this call.
		_, err = h.observe(ctx, in, read)
	}
	return err
}

type observation struct {
	turn     capability.HandoffTurn
	route    repo.SelectedJournal
	selected *bound
	reused   bool
}

func (h *Handoff) borrow(ctx context.Context, in capability.HandoffScope) (observation, error) {
	s := h.profile
	var stale clientport.ProfileClient
	defer func() { _ = s.release(ctx, stale) }()
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record, _, err := s.serve(in)
	if err != nil {
		return observation{}, err
	}
	if s.observer != nil && !s.observer.matches(in) {
		if s.clients[s.observer.client].borrowers == 0 {
			stale = s.observer.client
		}
		s.observer = nil
	}
	held := observation{route: record.turns[in.Turn].route, reused: s.observer != nil}
	held.turn, err = h.prepare(ctx, in, &s.observer, held.route, s.asking(in.Grant, in.Turn.TaskID, ""), false)
	if err == nil {
		held.selected = s.observer
		entry := s.clients[held.selected.client]
		entry.borrowers++
		s.clients[held.selected.client] = entry
	}
	return held, err
}

// observe runs read once. Reused says that the client was there before.
func (h *Handoff) observe(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) (reused bool, err error) {
	lasting := context.WithoutCancel(ctx)
	held, err := h.borrow(lasting, in)
	if err != nil {
		return held.reused, err
	}
	defer func() { h.profile.giveBack(lasting, held.selected, errors.Is(err, task.ErrUnknown)) }()
	return held.reused, read(ctx, held.turn, held.route)
}

// Only the last borrower retires a detached observer. Close waits for nobody:
// it ends a read that still runs, and release leaves the client to it.
func (s *Service) giveBack(ctx context.Context, selected *bound, lost bool) {
	s.d.Gate.Lock()
	if lost && s.observer == selected {
		s.observer = nil
	}
	entry := s.clients[selected.client]
	entry.borrowers--
	s.clients[selected.client] = entry
	retire := entry.borrowers == 0 && s.observer != selected
	s.d.Gate.Unlock()
	if retire {
		_ = s.release(ctx, selected.client)
	}
}
