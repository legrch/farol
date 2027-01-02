package session

// The traces a compaction left: its summary requests and the retirement of the
// conversation it replaced.

import (
	"context"
	"path/filepath"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	attemptIDInvalid  = Code("CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	attemptIDMismatch = Code("CONTEXT_SUMMARY_ATTEMPT_ID_MISMATCH")
)

// Attempt reads the summary request of an operation, or false when there is
// none.
func (s *Repo) Attempt(ctx context.Context, p repoport.TraceParams) (Attempt, bool, error) {
	if err := begin(ctx); err != nil {
		return Attempt{}, false, err
	}
	if !session.Named(p.OperationID) {
		return Attempt{}, false, refused(attemptIDInvalid)
	}
	attempt, found, err := s.attempt(Keyed(s.layout.Attempts(p.Binding), p.OperationID), p.Binding)
	if err == nil && found && attempt.OperationID != p.OperationID {
		return Attempt{}, false, refused(attemptIDMismatch)
	}
	return attempt, found, err
}

func (s *Repo) attempt(path string, binding session.Binding) (Attempt, bool, error) {
	return record(s, path, s.limits.AttemptClass(), func(value any) (Attempt, error) {
		return DecodeAttempt(value, binding)
	})
}

// Attempts lists every summary request a context still holds. One that cannot
// be read is an error, not a missing one.
func (s *Repo) Attempts(ctx context.Context, binding session.Binding) ([]Attempt, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	return s.attempts(binding)
}

func (s *Repo) attempts(binding session.Binding) ([]Attempt, error) {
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
func (s *Repo) DeleteAttempt(ctx context.Context, p repoport.TraceParams) error {
	if err := begin(ctx); err != nil {
		return err
	}
	if !session.Named(p.OperationID) {
		return refused(attemptIDInvalid)
	}
	defer s.owner(p.Binding)()
	return s.remove(Keyed(s.layout.Attempts(p.Binding), p.OperationID))
}

// retirement reads the retirement of a context, or false when there is none.
func (s *Repo) retirement(binding session.Binding) (Retirement, bool, error) {
	return record(s, s.layout.Retirement(binding), s.limits.RetirementClass(), func(value any) (Retirement, error) {
		return DecodeRetirement(value, binding)
	})
}
