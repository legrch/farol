package check

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// FinishCommand says how the page of the check ended.
type FinishCommand struct {
	ID     string
	Result operation.Result
}

type FinishResult struct{ Record operation.Record }

// Finish keeps the result, once. Whether the check stopped before its intent is
// what this owner knows, not what it is told. Nothing is kept over an intent that
// may be stored: the next start takes it for an unknown outcome.
func (s *Service) Finish(ctx context.Context, cmd FinishCommand) (*FinishResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	switch {
	case s.held == "" || s.held != cmd.ID:
		return nil, ErrUnavailable
	case s.doubted:
		return nil, ErrUnconfirmed
	}
	record, err := s.parts.Ledger.Retain(ctx, cmd.ID, s.intended, cmd.Result)
	if err != nil {
		// Refused or not, the ledger holds a check without its result.
		s.doubted = true
		return nil, err
	}
	s.held = ""
	return &FinishResult{Record: record}, nil
}
