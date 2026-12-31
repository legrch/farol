package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The right to be told of a stored row, which the row itself names: no saved
// route says which project, folder or model may be read.

// own reports a row of this owner's Codex that no Chat turn started.
func (s *Service) own(binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return binding.Provider == task.Codex && task.Owned(s.d.Origin.OwnerID, parent, admission)
}

// asked asks the caller. Nothing is read for one that may not ask.
func asked(ctx context.Context, caller capability.HandoffCaller) error {
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// told reads a row of ours for a caller, and the grant to tell it under.
func (s *Service) told(ctx context.Context, by capability.HandoffParty, taskID string) (*repo.Snapshot, *capability.HandoffGrant, error) {
	if err := asked(ctx, by.Caller); err != nil {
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
		return nil, nil, task.Absent(s.d.Journal.Fenced())
	}
	grant, err := s.d.Access.Reading(ctx, by, found.Task.Binding)
	if err != nil {
		return nil, nil, s.concealed(err)
	}
	return found, grant, nil
}

// listing is the reading grant of a listed binding, nil where its rows are left
// out.
func (s *Service) listing(ctx context.Context, by capability.HandoffParty, binding task.Binding) (*capability.HandoffGrant, error) {
	reader, err := s.d.Access.Reading(ctx, by, binding)
	switch {
	case task.RowAlone(err):
		return nil, nil
	case err != nil:
		return nil, task.ErrUnavailable
	}
	return reader, nil
}

// closing ends a read of one row, also one that failed: the folder, the project
// and the caller are asked again before the answer or the failure of the read is
// told.
func (s *Service) closing(ctx context.Context, by capability.HandoffParty, reader *capability.HandoffGrant, failed error) error {
	if err := s.d.Access.Reread(ctx, by, reader); err != nil {
		return s.concealed(err)
	}
	if err := by.Caller(ctx); err != nil {
		return err
	}
	return failed
}

// discloseJournal ends a list, for one of the grants whose rows it speaks of. A
// grant that is lost by then withholds the whole list, whatever refused it.
func (s *Service) discloseJournal(ctx context.Context, by capability.HandoffParty, reader *capability.HandoffGrant) error {
	if s.d.Access.Reread(ctx, by, reader) != nil {
		return task.ErrUnavailable
	}
	return by.Caller(ctx)
}

// concealed is the refusal a reader of one row is told. A row that is refused for
// itself answers as one that never was.
func (s *Service) concealed(err error) error {
	if task.RowAlone(err) {
		return task.Absent(s.d.Journal.Fenced())
	}
	return task.ErrUnavailable
}
