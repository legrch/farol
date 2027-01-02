package session

import (
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	publicationConflict = document.Code("CONTEXT_PUBLICATION_CHECKPOINT_CONFLICT")
	operationMismatch   = document.Code("CONTEXT_PUBLICATION_OPERATION_MISMATCH")
)

// Standing is what the store can prove about one publication.
type Standing string

const (
	Absent    Standing = "absent"
	Published Standing = "published"
	Unproven  Standing = "outcome_unknown"
)

// Observation is a publication as observed. Request is nil when only other
// records say the operation was admitted.
type Observation struct {
	Standing Standing
	Request  *document.Publication
	SHA256   string
}

type intent struct {
	request document.Publication
	sha     string
}

func (s *Repo) intent(path string, binding session.Binding) (intent, bool, error) {
	return record(s, path, s.limits.PublicationClass(), func(value any) (intent, error) {
		request, sha, err := document.DecodePublication(value, binding, s.limits.Content)
		return intent{request, sha}, err
	})
}

// publications reads every publication intent of a context.
func (s *Repo) publications(binding session.Binding) ([]document.Publication, error) {
	directory := s.layout.Checkpoints(binding)
	entries, err := names(directory)
	if err != nil {
		return nil, err
	}
	var out []document.Publication
	for _, name := range entries {
		if !disk.Prefixed(name, "publication-") {
			continue
		}
		original, found, err := s.intent(filepath.Join(directory, name), binding)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, original.request)
		}
	}
	return out, nil
}

// observe says what the store can prove about the publication of one
// operation. It never completes one.
func (s *Repo) observe(binding session.Binding, operationID string) (Observation, error) {
	var none Observation
	path := s.layout.Publication(binding, operationID)
	original, found, err := s.intent(path, binding)
	if err != nil {
		return none, err
	}
	if !found {
		recorded, err := s.operations(binding, false)
		switch {
		case err != nil:
			return none, err
		case recorded[operationID]:
			return Observation{Standing: Unproven}, nil
		}
		return Observation{Standing: Absent}, nil
	}
	if original.request.Checkpoint.OperationID != operationID {
		return none, refused(operationMismatch)
	}
	checkpoint, found, err := s.checkpoint(binding, original.request.Checkpoint.CheckpointID)
	if err != nil {
		return none, err
	}
	observed := Observation{Unproven, &original.request, original.sha}
	if found {
		if !same(checkpoint, original.request.Checkpoint) {
			return none, refused(publicationConflict)
		}
		// Either may have been named by a write that was not proven.
		file := disk.Keyed(s.layout.Checkpoints(binding), checkpoint.CheckpointID)
		for _, proven := range []string{path, file} {
			if err := s.resynced(proven); err != nil {
				return none, err
			}
		}
		observed.Standing = Published
	}
	return observed, nil
}
