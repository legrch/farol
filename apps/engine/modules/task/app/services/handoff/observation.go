package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The grant over which Codex may be asked about a stored row.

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
// It is asked for before the turnstile, for finding a Codex takes seconds.
func (s *Service) witnessing(ctx context.Context, binding task.Binding) *capability.HandoffGrant {
	grant, err := s.observing(ctx, binding, true)
	if err != nil {
		return nil
	}
	if control, err := s.checkProject(ctx, grant); err != nil || !control {
		return nil
	}
	return grant
}

// observe looks at a stored task over the observing grant, behind the turnstile.
// Without one, or while another call is inside, it answers what is stored.
func (s *Service) observe(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) (*repo.Snapshot, bool, error) {
	if grant != nil {
		if release := s.d.Lifetime.TryHold(ctx); release != nil {
			defer release()
			now, err := s.find(ctx, grant, found.Task.ID)
			if err != nil {
				return nil, false, err
			}
			return s.refresh(ctx, grant, now)
		}
	}
	return found, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
}

// unsettled is a row that Codex may still have something to say about.
func unsettled(found *repo.Snapshot) bool {
	return found.Pending != "" || found.Task.Lifecycle == task.Running
}
