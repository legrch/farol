package session

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	checkpointIDInvalid  = document.Code("CHECKPOINT_ID_INVALID")
	checkpointIDMismatch = document.Code("CHECKPOINT_ID_MISMATCH")
	checkpointConflict   = document.Code("CHECKPOINT_ID_CONFLICT")
	checkpointPublished  = document.Code("CONTEXT_PUBLICATION_CHECKPOINT_RETAINED")
)

type envelopeValue interface {
	Value() codec.Object
}

// same reports whether two values are spelled alike.
func same(a, b envelopeValue) bool {
	return string(session.Encode(a.Value())) == string(session.Encode(b.Value()))
}

// checkpoint reads a stored checkpoint, or false when there is none.
func (s *Repo) checkpoint(binding session.Binding, id string) (session.Envelope, bool, error) {
	if !session.Named(id) {
		return session.Envelope{}, false, refused(checkpointIDInvalid)
	}
	envelope, found, err := s.checkpointFile(disk.Keyed(s.layout.Checkpoints(binding), id), binding)
	if err == nil && found && envelope.CheckpointID != id {
		return session.Envelope{}, false, refused(checkpointIDMismatch)
	}
	return envelope, found, err
}

func (s *Repo) checkpointFile(path string, binding session.Binding) (session.Envelope, bool, error) {
	return record(s, path, s.limits.CheckpointClass(), func(value any) (session.Envelope, error) {
		return document.DecodeCheckpoint(value, binding, s.limits.Content)
	})
}

type storedCheckpoint struct {
	path     string
	envelope session.Envelope
}

// checkpoints reads every checkpoint of a context, in the order of their names.
func (s *Repo) checkpoints(binding session.Binding) ([]storedCheckpoint, error) {
	directory := s.layout.Checkpoints(binding)
	entries, err := names(directory)
	if err != nil {
		return nil, err
	}
	var out []storedCheckpoint
	for _, name := range entries {
		if !disk.IsKeyed(name) {
			continue
		}
		path := filepath.Join(directory, name)
		envelope, found, err := s.checkpointFile(path, binding)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, storedCheckpoint{path, envelope})
		}
	}
	return out, nil
}

// PutCheckpoint stores a checkpoint once under its id, then removes the ones
// past retention. A repeat makes the same one durable.
func (s *Repo) PutCheckpoint(ctx context.Context, envelope session.Envelope) error {
	if err := begin(ctx); err != nil {
		return err
	}
	valid, err := session.ValidateEnvelope(envelope.Value(), s.limits.Content)
	if err != nil {
		return refused(err)
	}
	if err := s.directory(s.layout.Checkpoints(valid.Binding)); err != nil {
		return err
	}
	path := disk.Keyed(s.layout.Checkpoints(valid.Binding), valid.CheckpointID)
	existing, found, err := s.checkpointFile(path, valid.Binding)
	if err != nil {
		return err
	}
	if found {
		if !same(existing, valid) {
			return refused(checkpointConflict)
		}
		return s.resynced(path)
	}
	if err := s.createCheckpoint(path, valid); err != nil {
		return err
	}
	defer s.owner(valid.Binding)()
	// The checkpoint is written: a failed pruning leaves the call unproven.
	return unproven(s.prune(valid.Binding, valid.CheckpointID))
}

// DeleteCheckpoint removes a checkpoint that no publication names. There being
// none is done.
func (s *Repo) DeleteCheckpoint(ctx context.Context, p repoport.DeleteCheckpointParams) error {
	if err := begin(ctx); err != nil {
		return err
	}
	defer s.owner(p.Binding)()
	stored, found, err := s.checkpoint(p.Binding, p.ID)
	if err != nil {
		return err
	}
	if found {
		_, published, err := s.intent(s.layout.Publication(p.Binding, stored.OperationID), p.Binding)
		if err != nil {
			return err
		}
		if published {
			return refused(checkpointPublished)
		}
	}
	return s.remove(disk.Keyed(s.layout.Checkpoints(p.Binding), p.ID))
}

// createCheckpoint writes a checkpoint, and accepts the same one written by
// another.
func (s *Repo) createCheckpoint(path string, envelope session.Envelope) error {
	data, err := document.EncodeCheckpoint(envelope, s.limits.Content)
	if err != nil {
		return refused(err)
	}
	created, err := s.create(path, s.limits.CheckpointClass(), data, nil)
	if err != nil || created {
		return err
	}
	original, found, err := s.checkpointFile(path, envelope.Binding)
	if err != nil {
		return err
	}
	if !found || !same(original, envelope) {
		return refused(checkpointConflict)
	}
	return s.resynced(path)
}
