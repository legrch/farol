package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// sweepCommand has where the last look ended and the grant it found.
type sweepCommand struct {
	After string
	Grant *capability.HandoffGrant
}

type sweepResult struct {
	// Unfinished also covers a busy turnstile. Only a later look can tell.
	Unfinished bool
	Last       string
	Grant      *capability.HandoffGrant
}

// sweep closes creates without a thread from the journal alone, then looks at one
// unfinished task over its observing grant, for which no Codex is started. A
// released start can coexist with a new one. Rotate in task ID order so a missing
// turn cannot starve the next task. A terminal event alone cannot
// establish the final text, and a missing turn is never an invitation to send.
func (s *Service) sweep(ctx context.Context, c sweepCommand) (*sweepResult, error) {
	busy := &sweepResult{Unfinished: true, Last: c.After, Grant: c.Grant}
	rows, held, err := s.closeUnstarted(ctx)
	if errors.Is(err, errTurnstile) {
		return busy, nil
	} else if err != nil {
		return nil, err
	}
	var ahead, behind []repo.Snapshot
	for _, row := range rows {
		before := row.Snapshot
		t := before.Task
		switch {
		case row.Unstarted || !s.own(t.Binding, t.Parent, t.Admission.Binding) || !before.Task.Unsettled(before.Pending):
		case t.ID > c.After:
			ahead = append(ahead, before)
		default:
			behind = append(behind, before)
		}
	}
	queue := append(ahead, behind...)
	for _, before := range queue {
		grant, err := s.kept(ctx, c.Grant, before.Task.Binding)
		// A refusal of this row alone leaves the look to the next one.
		if task.RowAlone(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		release := s.d.Lifetime.TryHold(ctx)
		if release == nil {
			busy.Grant = grant
			return busy, nil
		}
		defer release()
		found, err := s.find(ctx, grant, before.Task.ID)
		if err != nil {
			return nil, err
		}
		now, _, err := s.refresh(ctx, grant, found)
		if err != nil {
			return nil, err
		}
		return &sweepResult{Unfinished: held || now.Task.Unsettled(now.Pending) || len(queue) > 1, Last: before.Task.ID, Grant: grant}, nil
	}
	return &sweepResult{Unfinished: held}, nil
}

var errTurnstile = errors.New("another call is inside")

// closeUnstarted rejects the creates that never asked for a turn and answers the
// journal's rows. held says that one of those creates is still claimed.
func (s *Service) closeUnstarted(ctx context.Context) (rows []repo.ProfileTask, held bool, err error) {
	release := s.d.Lifetime.TryHold(ctx)
	if release == nil {
		return nil, false, errTurnstile
	}
	defer release()
	rows, err = s.d.Journal.List(ctx)
	if err != nil {
		return nil, false, task.ErrUnknown
	}
	for _, row := range rows {
		if !row.Unstarted || row.Snapshot.Task.Admission.Binding.OwnerID != s.d.Origin.OwnerID {
			continue
		}
		if err := s.rejectUnstarted(ctx, row.Snapshot); err == capability.ErrHandoffHeld {
			held = true
		} else if err != nil {
			return nil, false, err
		}
	}
	return rows, held, nil
}

// kept is the grant of the last look where it still is one for this binding, and
// otherwise a new one.
func (s *Service) kept(ctx context.Context, grant *capability.HandoffGrant, binding task.Binding) (*capability.HandoffGrant, error) {
	if grant != nil && grant.Selection.Binding().Same(binding) && s.d.Clock.Now().Before(grant.ExpiresAt) &&
		grant.Authority.Recheck(ctx, grant.Selection.Binding()) == nil {
		return grant, nil
	}
	return s.d.Access.Observing(ctx, s.d.Grants, binding, false)
}
