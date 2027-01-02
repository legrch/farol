package session

// The traces a compaction left: its summary requests and the retirement of the
// conversation it replaced.

import (
	"context"
	"path/filepath"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	attemptIDInvalid  = document.Code("CONTEXT_SUMMARY_ATTEMPT_ID_INVALID")
	attemptIDMismatch = document.Code("CONTEXT_SUMMARY_ATTEMPT_ID_MISMATCH")
)

// FindAttempt reads the summary request of an operation.
func (s *Repo) FindAttempt(ctx context.Context, p repoport.TraceParams) (*session.Attempt, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	if !session.Named(p.OperationID) {
		return nil, refused(attemptIDInvalid)
	}
	attempt, found, err := s.attempt(disk.Keyed(s.layout.Attempts(p.Binding), p.OperationID), p.Binding)
	if err == nil && found && attempt.OperationID != p.OperationID {
		return nil, refused(attemptIDMismatch)
	}
	if !found {
		return nil, err
	}
	return &attempt, err
}

func (s *Repo) attempt(path string, binding session.Binding) (session.Attempt, bool, error) {
	return record(s, path, s.limits.AttemptClass(), func(value any) (session.Attempt, error) {
		return document.DecodeAttempt(value, binding)
	})
}

// ListAttempts lists every summary request a context still holds. One that cannot
// be read is an error, not a missing one.
func (s *Repo) ListAttempts(ctx context.Context, binding session.Binding) ([]session.Attempt, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	return s.attempts(binding)
}

func (s *Repo) attempts(binding session.Binding) ([]session.Attempt, error) {
	directory := s.layout.Attempts(binding)
	entries, err := names(directory)
	if err != nil {
		return nil, err
	}
	var out []session.Attempt
	for _, name := range entries {
		if !disk.IsKeyed(name) {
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
	return s.remove(disk.Keyed(s.layout.Attempts(p.Binding), p.OperationID))
}

// retirement reads the retirement of a context, or false when there is none.
func (s *Repo) retirement(binding session.Binding) (session.Retirement, bool, error) {
	return record(s, s.layout.Retirement(binding), s.limits.RetirementClass(), func(value any) (session.Retirement, error) {
		return document.DecodeRetirement(value, binding)
	})
}
