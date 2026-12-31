package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The right to be told of a stored row, which the row itself names: no saved
// route says which project, folder or model may be read.

// own reports a row of this owner's Codex that no Chat turn started.
func (s *Service) own(binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return binding.Provider == task.Codex && parent == (task.Parent{}) && admission.OwnerID == s.d.Origin.OwnerID
}

// told reads a row of ours for a caller, and the grant to tell it under.
func (s *Service) told(ctx context.Context, caller capability.HandoffCaller, taskID string) (*repo.Snapshot, *capability.HandoffGrant, error) {
	if err := asked(ctx, caller); err != nil {
		return nil, nil, err
	}
	if !task.ID(taskID) {
		return nil, nil, task.ErrInvalid
	}
	found, err := s.d.Journal.Read(ctx, taskID)
	if err != nil {
		return nil, nil, task.ErrUnknown
	}
	if found == nil || !s.own(found.Task.Binding, found.Task.Parent, found.Task.Admission.Binding) {
		return nil, nil, task.ErrNotFound
	}
	grant, err := s.reading(ctx, found.Task.Binding)
	if err != nil {
		return nil, nil, err
	}
	return found, grant, nil
}

// reading is the grant to read the stored work of a binding. It has no control.
func (s *Service) reading(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	grant, err := s.d.Agents.Journal(ctx, binding)
	if err != nil {
		return nil, concealed(err)
	}
	if !s.live(grant) || grant.RecheckJournal == nil {
		return nil, task.ErrUnavailable
	}
	if _, err := s.checkProject(ctx, grant); err != nil {
		return nil, concealed(err)
	}
	reader := *grant
	reader.Control = false
	return &reader, nil
}

// listing is the reading grant of a listed binding with its folders checked, nil
// where its rows are left out.
func (s *Service) listing(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	reader, err := s.reading(ctx, binding)
	if err == nil {
		err = concealed(reader.RecheckJournal(ctx, binding))
	}
	if errors.Is(err, task.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return reader, nil
}

// concealed is the refusal a reader is told. A row that is refused for itself
// answers as one that never was.
func concealed(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, task.ErrAgentWorkspace), errors.Is(err, task.ErrIdentity):
		return task.ErrNotFound
	}
	return task.ErrUnavailable
}
