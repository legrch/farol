package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CollectCommand struct{ After string }

type CollectResult struct {
	// Unfinished also covers a busy turnstile. Only a later look can tell.
	Unfinished bool
	Last       string
}

// Collect closes creates without a thread from the journal alone. Provider
// observations require the current publication. A released
// start can coexist with a new one. Rotate in task ID order so a missing
// turn cannot starve the next task. A terminal event alone cannot
// establish the final text, and a missing turn is never an invitation to send.
func (s *Service) Collect(ctx context.Context, c CollectCommand) (*CollectResult, error) {
	release := s.d.Lifetime.TryHold(ctx)
	if release == nil {
		return &CollectResult{Unfinished: true, Last: c.After}, nil
	}
	defer release()
	rows, err := s.d.Journal.List(ctx)
	if err != nil {
		return nil, task.ErrUnknown
	}
	held := false
	for _, row := range rows {
		if !row.Unstarted || row.Snapshot.Task.Admission.Binding.OwnerID != s.d.Origin.OwnerID {
			continue
		}
		if err := s.rejectUnstarted(ctx, row.Snapshot); err == capability.ErrHandoffHeld {
			held = true
		} else if err != nil {
			return nil, err
		}
	}
	var grant *capability.HandoffGrant
	first, chosen, count := -1, -1, 0
	for index, row := range rows {
		before := row.Snapshot
		t := before.Task
		if row.Unstarted || t.Parent != (task.Parent{}) || t.Admission.Binding.OwnerID != s.d.Origin.OwnerID ||
			t.Binding.Provider != task.Codex || before.Pending == "" && t.Lifecycle != task.Running {
			continue
		}
		if grant == nil {
			grant, err = s.granted(ctx)
			if err != nil || !grant.Control {
				return nil, task.ErrUnavailable
			}
		}
		if !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			continue
		}
		count++
		if first < 0 {
			first = index
		}
		if chosen < 0 && t.ID > c.After {
			chosen = index
		}
	}
	if chosen < 0 {
		chosen = first
	}
	if chosen < 0 {
		return &CollectResult{Unfinished: held}, nil
	}
	before := rows[chosen].Snapshot
	now, _, err := s.refresh(ctx, grant, &before)
	if err != nil {
		return nil, err
	}
	return &CollectResult{Unfinished: held || now.Pending != "" || now.Task.Lifecycle == task.Running || count > 1, Last: before.Task.ID}, nil
}
