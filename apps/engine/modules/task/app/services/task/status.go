package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type StatusQuery struct{ TaskID string }

type StatusResult struct {
	Task               task.Task
	PendingOperationID string
}

func (s *Service) Status(ctx context.Context, req StatusQuery) (*StatusResult, error) {
	if !task.ID(req.TaskID) {
		return nil, task.ErrInvalid
	}
	snapshot, err := s.journal.Read(ctx, req.TaskID)
	if err != nil {
		return nil, classifiedRead(err)
	}
	if snapshot == nil {
		return nil, task.ErrNotFound
	}
	current := snapshot.Task
	// The task may have gone on to another turn since this one was admitted: an
	// owned service neither polls that turn nor tells its state.
	if s.owned != nil && current.Admission.Binding != s.selected {
		return nil, task.ErrIdentity
	}
	if err := s.recheck(ctx, current.Binding); err != nil {
		return nil, err
	}
	if current.CanObserve(snapshot.Pending) {
		provider := s.providers[current.Binding.Provider]
		if provider == nil {
			return nil, task.ErrUnavailable
		}
		observation, err := provider.Observe(ctx, current.Binding, current.Reference)
		// A delegation keeps waiting for a text that can be read.
		if err != nil || observation.Unreadable {
			return nil, task.ErrUnknown
		}
		current, err = current.Observe(observation.Reference, observation.Lifecycle, observation.Result)
		if err != nil {
			return nil, err
		}
		if s.journal.Observe(ctx, *snapshot, current) != nil {
			return nil, task.ErrUnknown
		}
	}
	if err := s.recheck(ctx, current.Binding); err != nil {
		return nil, err
	}
	return &StatusResult{current, snapshot.Pending}, nil
}
