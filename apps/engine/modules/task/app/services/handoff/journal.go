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
		return nil, nil, s.absent()
	}
	grant, err := s.reading(ctx, found.Task.Binding)
	if err != nil {
		return nil, nil, s.concealed(err)
	}
	return found, grant, nil
}

// reading is the grant to read the stored work of a binding, with the approval,
// the project and the folders asked. It has no control. Its refusal says why.
func (s *Service) reading(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	grant, err := s.d.Agents.Journal(ctx, binding)
	if err != nil {
		return nil, err
	}
	if !s.live(grant) || grant.RecheckJournal == nil {
		return nil, task.ErrUnavailable
	}
	if _, err := s.checkProject(ctx, grant); err != nil {
		return nil, err
	}
	if err := grant.RecheckJournal(ctx, binding); err != nil {
		return nil, err
	}
	reader := *grant
	reader.Control = false
	return &reader, nil
}

// listing is the reading grant of a listed binding, nil where its rows are left
// out.
func (s *Service) listing(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	reader, err := s.reading(ctx, binding)
	switch {
	case rowAlone(err):
		return nil, nil
	case err != nil:
		return nil, task.ErrUnavailable
	}
	return reader, nil
}

// rereading asks a reading grant again after the read, and says why it refuses.
func (s *Service) rereading(ctx context.Context, reader *capability.HandoffGrant) error {
	if err := reader.RecheckJournal(ctx, reader.Selection.Binding()); err != nil {
		return err
	}
	if _, err := s.checkProject(ctx, reader); err != nil {
		return err
	}
	if !s.d.Clock.Now().Before(reader.ExpiresAt) {
		return task.ErrUnavailable
	}
	return nil
}

// closing ends a read of one row, also one that failed: the folder, the project
// and the caller are asked again before the answer or the failure of the read is
// told.
func (s *Service) closing(ctx context.Context, caller capability.HandoffCaller, reader *capability.HandoffGrant, failed error) error {
	if err := s.rereading(ctx, reader); err != nil {
		return s.concealed(err)
	}
	if err := caller(ctx); err != nil {
		return err
	}
	return failed
}

// discloseJournal ends a list, for one of the grants whose rows it speaks of. A
// grant that is lost by then withholds the whole list, whatever refused it.
func (s *Service) discloseJournal(ctx context.Context, caller capability.HandoffCaller, reader *capability.HandoffGrant) error {
	if s.rereading(ctx, reader) != nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// rowAlone reports a refusal that concerns the folder of one row and not the
// publication that is asked for every row.
func rowAlone(err error) bool {
	return errors.Is(err, task.ErrAgentWorkspace) || errors.Is(err, task.ErrIdentity) || errors.Is(err, task.ErrAgentProject)
}

// concealed is the refusal a reader of one row is told. A row that is refused for
// itself answers as one that never was.
func (s *Service) concealed(err error) error {
	if rowAlone(err) {
		return s.absent()
	}
	return task.ErrUnavailable
}

// absent answers for an ID that names no row the caller may be told of, whether
// there is one or not. A fenced journal cannot say that there is none.
func (s *Service) absent() error {
	if s.d.Journal.Fenced() {
		return task.ErrUnknown
	}
	return task.ErrNotFound
}
