package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// refresh asks Codex about an unknown outcome and a running turn, and stores what
// it saw. Observed says that the task is as it is now: it has ended, or its turn
// was just seen. The caller holds the lifetime's turnstile.
func (s *Service) refresh(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (now *repo.Snapshot, observed bool, err error) {
	if before.Pending != "" {
		settled, running, err := s.settle(ctx, grant, before)
		if err != nil {
			return before, false, nil
		}
		if before = settled; before.Pending != "" {
			return before, running, nil
		}
	}
	if before.Task.Lifecycle != task.Running {
		return before, true, nil
	}
	var storeErr error
	failed := s.d.Lifetime.Read(ctx, capability.HandoffScope{Grant: grant, Turn: before.Task.Admission.Binding.Current()}, func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		seen, err := look(ctx, turn, grant.Selection.Binding(), before.Task.Reference)
		if err != nil {
			return err
		}
		next, err := before.Task.Observe(seen.Reference, seen.Lifecycle, seen.Result)
		if err != nil {
			return err
		}
		// Read can reconnect on a provider failure. Never repeat a journal
		// write whose outcome is unknown, or publish an unchanged poll.
		if next != before.Task {
			storeErr = route.Observe(context.WithoutCancel(ctx), *before, next)
		}
		return nil
	})
	if failed != nil || storeErr != nil {
		return before, false, nil
	}
	now, err = s.find(ctx, grant, before.Task.ID)
	return now, err == nil, err
}

// look reads one turn, under the binding of today: the volume may have been
// renumbered since the turn was started.
func look(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	seen, err := turn.Observe(ctx, binding, at)
	if err == nil && (seen.Reference != at || seen.Lifecycle != task.Running && !seen.Lifecycle.Terminal()) {
		err = task.ErrIdentity
	}
	return seen, err
}

// A read-only slot sees the journal. Only a controller holding the turnstile
// may settle a pending operation or refresh a running turn.
func (s *Service) latest(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, bool, error) {
	var release func()
	if grant.Control {
		release = s.d.Lifetime.TryHold(ctx)
		if release != nil {
			defer release()
		}
	}
	found, err := s.find(ctx, grant, taskID)
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return found, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
	}
	return s.refresh(ctx, grant, found)
}
