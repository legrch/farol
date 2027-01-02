package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	stateBindingMismatch = document.Code("CONTEXT_STATE_BINDING_MISMATCH")
	completionCheckpoint = document.Code("CONTEXT_COMPLETION_CHECKPOINT_MISMATCH")
	completionConflict   = document.Code("CONTEXT_COMPLETION_CONFLICT")
)

// FindSession reads the session of a context.
func (s *Repo) FindSession(ctx context.Context, binding session.Binding) (*session.Session, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	record, found, err := s.load(binding)
	if !found {
		return nil, err
	}
	return &record, err
}

func (s *Repo) load(binding session.Binding) (session.Session, bool, error) {
	return record(s, s.layout.Session(binding), s.limits.SessionClass(), func(value any) (session.Session, error) {
		return document.DecodeSession(value, binding)
	})
}

// SaveSession replaces the session of a context. It needs the grant while a lease
// stands, and one that completes an epoch under it also writes the proof of the
// completed operation.
func (s *Repo) SaveSession(ctx context.Context, p repoport.SaveSessionParams) error {
	if err := begin(ctx); err != nil {
		return err
	}
	defer s.owner(p.Next.Binding())()
	data, err := document.EncodeSession(p.Next)
	if err != nil {
		return refused(err)
	}
	if err := s.assert(p.Next.Binding(), p.Grant); err != nil {
		return err
	}
	existing, found, err := s.load(p.Next.Binding())
	if err != nil {
		return err
	}
	if found && existing.Binding() != p.Next.Binding() {
		return refused(stateBindingMismatch)
	}
	if err := s.directory(s.layout.Task(p.Next.Binding())); err != nil {
		return err
	}
	if err := s.disk.Replace(s.layout.Session(p.Next.Binding()), s.limits.SessionClass(), data, func() error {
		return s.assert(p.Next.Binding(), p.Grant)
	}); err != nil {
		return err
	}
	if p.Grant == nil || !found || !existing.RetiredBy(p.Next) {
		return nil
	}
	// The session is written: what fails from here leaves it unproven.
	return unproven(s.complete(p.Next, p.Grant))
}

func (s *Repo) complete(next session.Session, grant *session.Grant) error {
	checkpoint, found, err := s.accepted(next)
	if err != nil {
		return err
	}
	if !found {
		return completionCheckpoint
	}
	proof := document.Completion{
		Admission:        checkpoint.Admission(),
		CheckpointID:     checkpoint.CheckpointID,
		CheckpointSHA256: document.Digest(checkpoint.Value()),
	}
	if err := s.admitted(proof.Admission); err != nil {
		return err
	}
	data, err := document.EncodeCompletion(proof)
	if err != nil {
		return err
	}
	path := s.layout.Completion(next.Binding(), checkpoint.OperationID)
	created, err := s.create(path, s.limits.CompletionClass(), data, func() error {
		return s.assert(next.Binding(), grant)
	})
	if err != nil || created {
		return err
	}
	stored, found, err := s.completion(next.Binding(), checkpoint.OperationID)
	if err != nil {
		return err
	}
	if !found || stored != proof {
		return completionConflict
	}
	return s.settled(path)
}
