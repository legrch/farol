package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	stateBindingMismatch = Code("CONTEXT_STATE_BINDING_MISMATCH")
	completionCheckpoint = Code("CONTEXT_COMPLETION_CHECKPOINT_MISMATCH")
	completionConflict   = Code("CONTEXT_COMPLETION_CONFLICT")
)

// Load reads the session of a context, or false when it has none.
func (s *Store) Load(ctx context.Context, binding session.Binding) (session.Session, bool, error) {
	if err := begin(ctx); err != nil {
		return session.Session{}, false, err
	}
	return s.load(binding)
}

func (s *Store) load(binding session.Binding) (session.Session, bool, error) {
	return record(s, s.layout.Session(binding), s.limits.SessionClass(), func(value any) (session.Session, error) {
		return DecodeSession(value, binding)
	})
}

// Save replaces the session of a context. It needs the grant while a lease
// stands, and one that completes an epoch under it also writes the proof of the
// completed operation.
func (s *Store) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	if err := begin(ctx); err != nil {
		return err
	}
	defer s.owner(next.Binding)()
	data, err := EncodeSession(next)
	if err != nil {
		return refused(err)
	}
	if err := s.assert(next.Binding, grant); err != nil {
		return err
	}
	existing, found, err := s.load(next.Binding)
	if err != nil {
		return err
	}
	if found && existing.Binding != next.Binding {
		return refused(stateBindingMismatch)
	}
	if err := s.directory(s.layout.Task(next.Binding)); err != nil {
		return err
	}
	if err := s.disk.Replace(s.layout.Session(next.Binding), s.limits.SessionClass(), data, func() error {
		return s.assert(next.Binding, grant)
	}); err != nil {
		return err
	}
	if grant == nil || !found {
		return nil
	}
	epoch, request, completes := retiredEpoch(existing, next)
	if !completes {
		return nil
	}
	// The session is written: what fails from here leaves it unproven.
	return unproven(s.complete(next, grant, epoch, request))
}

func (s *Store) complete(next session.Session, grant *session.Grant, epoch int64, request session.Request) error {
	checkpoint, found := session.Envelope{}, false
	if next.LastCheckpointID != nil {
		var err error
		if checkpoint, found, err = s.checkpoint(next.Binding, *next.LastCheckpointID); err != nil {
			return err
		}
	}
	if !found || checkpoint.Epoch != epoch || requested(checkpoint) != request {
		return completionCheckpoint
	}
	proof := Completion{
		Admission:    session.Admission{Binding: next.Binding, SourceEpoch: checkpoint.Epoch, Request: request},
		CheckpointID: checkpoint.CheckpointID, CheckpointSHA256: Digest(checkpoint.Value()),
	}
	if err := s.admitted(proof.Admission); err != nil {
		return err
	}
	data, err := EncodeCompletion(proof)
	if err != nil {
		return err
	}
	path := s.layout.Completion(next.Binding, checkpoint.OperationID)
	created, err := s.create(path, s.limits.CompletionClass(), data, func() error {
		return s.assert(next.Binding, grant)
	})
	if err != nil || created {
		return err
	}
	stored, found, err := s.completion(next.Binding, checkpoint.OperationID)
	if err != nil {
		return err
	}
	if !found || stored != proof {
		return completionConflict
	}
	return s.settled(path)
}
