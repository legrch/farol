package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The grant over which Codex may be asked about a stored row, and the time a
// read gives the look at it.

const (
	// lookBudget is all that a look at a stored row takes from a read.
	lookBudget = 12 * time.Second
	// answerBudget is left of the caller's time to answer the stored row.
	answerBudget = 2 * time.Second
)

// looking is the context of one look: a slow or failed one never costs the
// stored answer.
func (s *Service) looking(ctx context.Context) (context.Context, context.CancelFunc) {
	end := s.d.Clock.Now().Add(lookBudget)
	if deadline, ok := ctx.Deadline(); ok && deadline.Add(-answerBudget).Before(end) {
		end = deadline.Add(-answerBudget)
	}
	return s.within(ctx, end)
}

// observing is that grant for the binding of a row. begin lets a Codex be
// started for it.
func (s *Service) observing(ctx context.Context, binding task.Binding, begin bool) (*capability.HandoffGrant, error) {
	// The saved route goes first while it lasts, and leaves with it.
	if grant, err := s.granted(ctx); err == nil && grant.Control && grant.Selection.Binding().Same(binding) {
		return grant, nil
	}
	candidate, err := s.d.Work.Stored(ctx, binding, begin)
	if err != nil {
		return nil, err
	}
	grant, err := s.d.Agents.Execute(ctx, candidate)
	if err != nil {
		return nil, err
	}
	if !s.live(grant) || !grant.Control {
		return nil, task.ErrUnavailable
	}
	if !grant.Selection.Binding().Same(binding) {
		return nil, task.ErrIdentity
	}
	return grant, nil
}

// witnessing is observing for the participant of a slot, who has to control the
// folder too. It is nil where there is none: that fails no read of stored facts.
// It is asked for before the turnstile, for finding a Codex takes seconds. A
// launch that may only see starts no server.
func (s *Service) witnessing(ctx context.Context, binding task.Binding) *capability.HandoffGrant {
	grant, err := s.observing(ctx, binding, s.rights.Create || s.rights.Control)
	if err != nil {
		return nil
	}
	if control, err := s.checkProject(ctx, grant); err != nil || !control {
		return nil
	}
	return grant
}

// observe looks at a stored task over the observing grant, behind the turnstile.
// Without one, while another call is inside, or once the look's time is over, it
// answers what is stored. The grant it returns is nil after such a time, and is
// what may be offered and read over. A caller that has left is told nothing.
func (s *Service) observe(ctx, looking context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) (*repo.Snapshot, *capability.HandoffGrant, bool, error) {
	if grant != nil {
		if release := s.d.Lifetime.TryHold(looking); release != nil {
			defer release()
			now, err := s.find(looking, grant, found.Task.ID)
			observed := false
			if err == nil {
				now, observed, err = s.refresh(looking, grant, now)
			}
			if looking.Err() == nil {
				return now, grant, observed, err
			}
			// The look may have stored something.
			if ctx.Err() == nil {
				if found, err = s.find(ctx, grant, found.Task.ID); err != nil {
					return nil, nil, false, err
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, nil, false, task.ErrUnavailable
	}
	if looking.Err() != nil {
		grant = nil
	}
	return found, grant, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
}

// unsettled is a row that Codex may still have something to say about.
func unsettled(found *repo.Snapshot) bool {
	return found.Pending != "" || found.Task.Lifecycle == task.Running
}
