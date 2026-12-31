package session

// The traces a compaction left: its summary requests and the retirement of the
// conversation it replaced.

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	attemptIDInvalid  = Code("CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	attemptIDMismatch = Code("CONTEXT_SUMMARY_ATTEMPT_ID_MISMATCH")
)

// Attempt reads the summary request of an operation, or false when there is
// none.
func (s *Store) Attempt(ctx context.Context, binding session.Binding, operationID string) (Attempt, bool, error) {
	if err := begin(ctx); err != nil {
		return Attempt{}, false, err
	}
	if !session.Named(operationID) {
		return Attempt{}, false, refused(attemptIDInvalid)
	}
	attempt, found, err := s.attempt(Keyed(s.layout.Attempts(binding), operationID), binding)
	if err == nil && found && attempt.OperationID != operationID {
		return Attempt{}, false, refused(attemptIDMismatch)
	}
	return attempt, found, err
}

func (s *Store) attempt(path string, binding session.Binding) (Attempt, bool, error) {
	return record(s, path, s.limits.AttemptClass(), func(value any) (Attempt, error) {
		return DecodeAttempt(value, binding)
	})
}

// Attempts lists every summary request a context still holds. One that cannot
// be read is an error, not a missing one.
func (s *Store) Attempts(ctx context.Context, binding session.Binding) ([]Attempt, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	return s.attempts(binding)
}

func (s *Store) attempts(binding session.Binding) ([]Attempt, error) {
	directory := s.layout.Attempts(binding)
	entries, err := names(directory)
	if err != nil {
		return nil, err
	}
	var out []Attempt
	for _, name := range entries {
		if !keyed(name) {
			continue
		}
		attempt, found, err := s.attempt(filepath.Join(directory, name), binding)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, attempt)
		}
	}
	return out, nil
}

// DeleteAttempt removes the trace of a summary request.
func (s *Store) DeleteAttempt(ctx context.Context, binding session.Binding, operationID string) error {
	if err := begin(ctx); err != nil {
		return err
	}
	if !session.Named(operationID) {
		return refused(attemptIDInvalid)
	}
	defer s.owner(binding)()
	return s.remove(Keyed(s.layout.Attempts(binding), operationID))
}

// retirement reads the retirement of a context, or false when there is none.
func (s *Store) retirement(binding session.Binding) (Retirement, bool, error) {
	return record(s, s.layout.Retirement(binding), s.limits.RetirementClass(), func(value any) (Retirement, error) {
		return DecodeRetirement(value, binding)
	})
}
