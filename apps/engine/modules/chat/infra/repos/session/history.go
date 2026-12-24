package session

// The traces a compaction leaves: its summary requests and the retirement of
// the conversation it replaced.

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	attemptIDInvalid   = Code("CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	attemptIDMismatch  = Code("CONTEXT_SUMMARY_ATTEMPT_ID_MISMATCH")
	attemptConflict    = Code("CONTEXT_SUMMARY_ATTEMPT_CONFLICT")
	retirementConflict = Code("CONTEXT_RETIREMENT_CONFLICT")
)

var ranks = map[Progress]int{Prepared: 0, PossibleSend: 1, Unresolved: 2}

// rewrites reports whether next may not follow the recorded attempt: it only
// moves forward and never rewrites what an earlier write fixed.
func rewrites(recorded, next Attempt) bool {
	fixed := func(a, b *string) bool { return a == nil || equal(a, b) }
	return recorded.OperationID != next.OperationID || recorded.Source != next.Source ||
		recorded.SourceBoundary != next.SourceBoundary || recorded.Binding != next.Binding ||
		ranks[next.Phase] < ranks[recorded.Phase] || !fixed(recorded.ConversationURL, next.ConversationURL) ||
		!fixed(recorded.TurnUserID, next.TurnUserID) || !fixed(recorded.TurnAssistantID, next.TurnAssistantID)
}

// PutAttempt records how far the summary request of an operation has come.
func (s *Store) PutAttempt(ctx context.Context, attempt Attempt) error {
	if err := begin(ctx); err != nil {
		return err
	}
	data, err := EncodeAttempt(attempt)
	if err != nil {
		return refused(err)
	}
	defer s.owner(attempt.Binding)()
	if err := s.directory(s.layout.Attempts(attempt.Binding)); err != nil {
		return err
	}
	path := Keyed(s.layout.Attempts(attempt.Binding), attempt.OperationID)
	existing, found, err := s.attempt(path, attempt.Binding)
	if err != nil {
		return err
	}
	if found {
		if rewrites(existing, attempt) {
			return refused(attemptConflict)
		}
		if string(session.Encode(attemptValue(existing))) == string(session.Encode(attemptValue(attempt))) {
			return s.settled(path)
		}
	}
	return s.disk.Replace(path, s.limits.AttemptClass(), data, nil)
}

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

// PutRetirement keeps one retirement a task: the same again, or one of a later
// epoch.
func (s *Store) PutRetirement(ctx context.Context, retirement Retirement) error {
	if err := begin(ctx); err != nil {
		return err
	}
	data, err := EncodeRetirement(retirement)
	if err != nil {
		return refused(err)
	}
	defer s.owner(retirement.Binding)()
	if err := s.directory(s.layout.Task(retirement.Binding)); err != nil {
		return err
	}
	path := s.layout.Retirement(retirement.Binding)
	existing, found, err := s.retirement(retirement.Binding)
	if err != nil {
		return err
	}
	if found {
		if existing == retirement {
			return s.settled(path)
		}
		if existing.Epoch >= retirement.Epoch {
			return refused(retirementConflict)
		}
	}
	return s.disk.Replace(path, s.limits.RetirementClass(), data, nil)
}

// Retirement reads the retirement of a context, or false when there is none.
func (s *Store) Retirement(ctx context.Context, binding session.Binding) (Retirement, bool, error) {
	if err := begin(ctx); err != nil {
		return Retirement{}, false, err
	}
	return s.retirement(binding)
}

func (s *Store) retirement(binding session.Binding) (Retirement, bool, error) {
	return record(s, s.layout.Retirement(binding), s.limits.RetirementClass(), func(value any) (Retirement, error) {
		return DecodeRetirement(value, binding)
	})
}
